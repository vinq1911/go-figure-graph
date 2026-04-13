package graph

import (
	"encoding/gob"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

// Graph is a thread-safe in-memory code knowledge graph with adjacency-list
// indexes. All lookups are O(1) map access. BFS traversal operates directly
// on adjacency slices without copying. Persistence via gob serialization.
type Graph struct {
	mu sync.RWMutex

	nodes map[uint32]*Node          // id -> node
	byName map[string]uint32        // qualified_name -> id
	byFile map[string][]uint32      // file_path -> node ids
	byKind map[NodeKind][]uint32    // kind -> node ids

	forward  map[uint32][]Edge      // node -> outgoing edges
	backward map[uint32][]Edge      // node -> incoming edges

	edges []Edge                    // all edges (for serialization/stats)

	nextID atomic.Uint32
}

// New creates an empty graph.
func New() *Graph {
	return &Graph{
		nodes:    make(map[uint32]*Node),
		byName:   make(map[string]uint32),
		byFile:   make(map[string][]uint32),
		byKind:   make(map[NodeKind][]uint32),
		forward:  make(map[uint32][]Edge),
		backward: make(map[uint32][]Edge),
	}
}

// ---------- CRUD ----------

// AddNode inserts a node and indexes it. Assigns an auto-incremented ID.
// Returns the assigned ID. If a node with the same QualifiedName exists,
// it is replaced (old ID is reused).
func (g *Graph) AddNode(n Node) uint32 {
	g.mu.Lock()
	defer g.mu.Unlock()

	// Replace if exists
	if existingID, ok := g.byName[n.QualifiedName]; ok {
		g.removeNodeLocked(existingID)
		n.ID = existingID
	} else {
		n.ID = g.nextID.Add(1)
	}

	g.nodes[n.ID] = &n
	g.byName[n.QualifiedName] = n.ID
	g.byFile[n.FilePath] = append(g.byFile[n.FilePath], n.ID)
	g.byKind[n.Kind] = append(g.byKind[n.Kind], n.ID)
	return n.ID
}

// AddEdge inserts a directed edge. Both source and target must exist.
func (g *Graph) AddEdge(e Edge) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.addEdgeLocked(e)
}

func (g *Graph) addEdgeLocked(e Edge) error {
	if _, ok := g.nodes[e.Source]; !ok {
		return fmt.Errorf("source node %d not found", e.Source)
	}
	if _, ok := g.nodes[e.Target]; !ok {
		return fmt.Errorf("target node %d not found", e.Target)
	}
	if e.Weight == 0 {
		e.Weight = e.Kind.DefaultWeight()
	}
	g.forward[e.Source] = append(g.forward[e.Source], e)
	g.backward[e.Target] = append(g.backward[e.Target], e)
	g.edges = append(g.edges, e)
	return nil
}

// RemoveNode removes a node and all its edges.
func (g *Graph) RemoveNode(id uint32) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.removeNodeLocked(id)
}

func (g *Graph) removeNodeLocked(id uint32) {
	n, ok := g.nodes[id]
	if !ok {
		return
	}

	// Remove from indexes
	delete(g.byName, n.QualifiedName)
	g.removeFromSlice(&g.byFile, n.FilePath, id)
	g.removeFromKindSlice(n.Kind, id)

	// Remove edges
	g.removeEdgesForNode(id)

	delete(g.nodes, id)
}

func (g *Graph) removeFromSlice(m *map[string][]uint32, key string, id uint32) {
	s := (*m)[key]
	for i, v := range s {
		if v == id {
			(*m)[key] = append(s[:i], s[i+1:]...)
			if len((*m)[key]) == 0 {
				delete(*m, key)
			}
			return
		}
	}
}

func (g *Graph) removeFromKindSlice(kind NodeKind, id uint32) {
	s := g.byKind[kind]
	for i, v := range s {
		if v == id {
			g.byKind[kind] = append(s[:i], s[i+1:]...)
			return
		}
	}
}

func (g *Graph) removeEdgesForNode(id uint32) {
	// Remove from forward adjacency of this node
	delete(g.forward, id)
	// Remove from backward adjacency of this node
	delete(g.backward, id)

	// Remove edges targeting this node from other nodes' forward lists
	for src, fwd := range g.forward {
		filtered := fwd[:0]
		for _, e := range fwd {
			if e.Target != id {
				filtered = append(filtered, e)
			}
		}
		if len(filtered) == 0 {
			delete(g.forward, src)
		} else {
			g.forward[src] = filtered
		}
	}

	// Remove edges sourcing from this node in other nodes' backward lists
	for tgt, bwd := range g.backward {
		filtered := bwd[:0]
		for _, e := range bwd {
			if e.Source != id {
				filtered = append(filtered, e)
			}
		}
		if len(filtered) == 0 {
			delete(g.backward, tgt)
		} else {
			g.backward[tgt] = filtered
		}
	}

	// Rebuild flat edges slice
	g.rebuildEdgeSlice()
}

func (g *Graph) rebuildEdgeSlice() {
	g.edges = g.edges[:0]
	for _, fwd := range g.forward {
		g.edges = append(g.edges, fwd...)
	}
}

// ReplaceFile atomically removes all nodes (and their edges) belonging to
// filePath, then inserts the new nodes and edges. This is the primary
// incremental update operation.
func (g *Graph) ReplaceFile(filePath string, nodes []Node, edges []Edge) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	// Remove old nodes for this file
	if oldIDs, ok := g.byFile[filePath]; ok {
		// Copy to avoid mutation during iteration
		ids := make([]uint32, len(oldIDs))
		copy(ids, oldIDs)
		for _, id := range ids {
			g.removeNodeLocked(id)
		}
	}

	// Insert new nodes
	idMap := make(map[uint32]uint32, len(nodes)) // old temp ID -> new ID
	for i := range nodes {
		n := &nodes[i]
		oldID := n.ID
		n.ID = g.nextID.Add(1)
		idMap[oldID] = n.ID

		g.nodes[n.ID] = n
		g.byName[n.QualifiedName] = n.ID
		g.byFile[n.FilePath] = append(g.byFile[n.FilePath], n.ID)
		g.byKind[n.Kind] = append(g.byKind[n.Kind], n.ID)
	}

	// Insert new edges (remap IDs if needed)
	for _, e := range edges {
		if newID, ok := idMap[e.Source]; ok {
			e.Source = newID
		}
		if newID, ok := idMap[e.Target]; ok {
			e.Target = newID
		}
		if err := g.addEdgeLocked(e); err != nil {
			// Edge references node outside this file -- skip silently
			// (cross-file edges are resolved in a second pass)
			continue
		}
	}

	return nil
}

// ---------- Lookups ----------

// Node returns a node by ID, or nil if not found. The returned pointer
// must not be modified without holding the write lock.
func (g *Graph) Node(id uint32) *Node {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.nodes[id]
}

// NodeByName returns a node by qualified name, or nil.
func (g *Graph) NodeByName(qualifiedName string) *Node {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if id, ok := g.byName[qualifiedName]; ok {
		return g.nodes[id]
	}
	return nil
}

// NodesByFile returns all node IDs in a file.
func (g *Graph) NodesByFile(filePath string) []uint32 {
	g.mu.RLock()
	defer g.mu.RUnlock()
	ids := g.byFile[filePath]
	out := make([]uint32, len(ids))
	copy(out, ids)
	return out
}

// NodesByKind returns all node IDs of a given kind.
func (g *Graph) NodesByKind(kind NodeKind) []uint32 {
	g.mu.RLock()
	defer g.mu.RUnlock()
	ids := g.byKind[kind]
	out := make([]uint32, len(ids))
	copy(out, ids)
	return out
}

// ForwardEdges returns outgoing edges from a node.
func (g *Graph) ForwardEdges(id uint32) []Edge {
	g.mu.RLock()
	defer g.mu.RUnlock()
	fwd := g.forward[id]
	out := make([]Edge, len(fwd))
	copy(out, fwd)
	return out
}

// BackwardEdges returns incoming edges to a node.
func (g *Graph) BackwardEdges(id uint32) []Edge {
	g.mu.RLock()
	defer g.mu.RUnlock()
	bwd := g.backward[id]
	out := make([]Edge, len(bwd))
	copy(out, bwd)
	return out
}

// Size returns the number of nodes.
func (g *Graph) Size() int {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return len(g.nodes)
}

// EdgeCount returns the number of edges.
func (g *Graph) EdgeCount() int {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return len(g.edges)
}

// Files returns all file paths in the graph.
func (g *Graph) Files() []string {
	g.mu.RLock()
	defer g.mu.RUnlock()
	files := make([]string, 0, len(g.byFile))
	for f := range g.byFile {
		files = append(files, f)
	}
	sort.Strings(files)
	return files
}

// AllNodes returns all nodes. The caller must not modify the returned nodes.
func (g *Graph) AllNodes() []*Node {
	g.mu.RLock()
	defer g.mu.RUnlock()
	out := make([]*Node, 0, len(g.nodes))
	for _, n := range g.nodes {
		out = append(out, n)
	}
	return out
}

// ---------- Traversal ----------

// ImpactRadius performs a bidirectional BFS from the seed node, returning
// all reachable nodes within maxDepth hops. maxNodes caps the result size.
func (g *Graph) ImpactRadius(seedID uint32, maxDepth, maxNodes int) []ImpactResult {
	g.mu.RLock()
	defer g.mu.RUnlock()

	if _, ok := g.nodes[seedID]; !ok {
		return nil
	}

	type entry struct {
		id    uint32
		depth int
	}

	visited := make(map[uint32]int) // id -> depth
	visited[seedID] = 0
	queue := []entry{{seedID, 0}}

	for len(queue) > 0 && len(visited) < maxNodes {
		cur := queue[0]
		queue = queue[1:]

		if cur.depth >= maxDepth {
			continue
		}
		nextDepth := cur.depth + 1

		// Forward edges
		for _, e := range g.forward[cur.id] {
			if _, seen := visited[e.Target]; !seen {
				visited[e.Target] = nextDepth
				queue = append(queue, entry{e.Target, nextDepth})
				if len(visited) >= maxNodes {
					break
				}
			}
		}

		if len(visited) >= maxNodes {
			break
		}

		// Backward edges
		for _, e := range g.backward[cur.id] {
			if _, seen := visited[e.Source]; !seen {
				visited[e.Source] = nextDepth
				queue = append(queue, entry{e.Source, nextDepth})
				if len(visited) >= maxNodes {
					break
				}
			}
		}
	}

	// Don't include seed in results
	delete(visited, seedID)

	results := make([]ImpactResult, 0, len(visited))
	for id, depth := range visited {
		results = append(results, ImpactResult{NodeID: id, Depth: depth})
	}

	// Sort by depth, then by ID for determinism
	sort.Slice(results, func(i, j int) bool {
		if results[i].Depth != results[j].Depth {
			return results[i].Depth < results[j].Depth
		}
		return results[i].NodeID < results[j].NodeID
	})

	return results
}

// BFS performs a forward-only BFS from seedID, returning visited node IDs
// in traversal order. Used for execution flow tracing.
func (g *Graph) BFS(seedID uint32, maxDepth, maxNodes int) []uint32 {
	g.mu.RLock()
	defer g.mu.RUnlock()

	if _, ok := g.nodes[seedID]; !ok {
		return nil
	}

	type entry struct {
		id    uint32
		depth int
	}

	visited := make(map[uint32]bool)
	visited[seedID] = true
	queue := []entry{{seedID, 0}}
	var result []uint32
	result = append(result, seedID)

	for len(queue) > 0 && len(result) < maxNodes {
		cur := queue[0]
		queue = queue[1:]

		if cur.depth >= maxDepth {
			continue
		}

		for _, e := range g.forward[cur.id] {
			if !visited[e.Target] {
				visited[e.Target] = true
				result = append(result, e.Target)
				queue = append(queue, entry{e.Target, cur.depth + 1})
				if len(result) >= maxNodes {
					break
				}
			}
		}
	}

	return result
}

// ---------- Search ----------

// KeywordSearch finds nodes whose Name or QualifiedName contains all query
// tokens (case-insensitive AND matching). Returns results sorted by relevance.
func (g *Graph) KeywordSearch(query string, maxResults int) []SearchResult {
	g.mu.RLock()
	defer g.mu.RUnlock()

	tokens := tokenize(query)
	if len(tokens) == 0 {
		return nil
	}

	var results []SearchResult
	for _, n := range g.nodes {
		score := matchScore(n, tokens)
		if score > 0 {
			results = append(results, SearchResult{NodeID: n.ID, Score: score})
		}
	}

	sort.Slice(results, func(i, j int) bool {
		return results[i].Score > results[j].Score
	})

	if len(results) > maxResults {
		results = results[:maxResults]
	}
	return results
}

func tokenize(query string) []string {
	words := strings.Fields(strings.ToLower(query))
	var tokens []string
	for _, w := range words {
		w = strings.TrimSpace(w)
		if w != "" {
			tokens = append(tokens, w)
		}
	}
	return tokens
}

func matchScore(n *Node, tokens []string) float32 {
	nameLower := strings.ToLower(n.Name)
	qualLower := strings.ToLower(n.QualifiedName)

	var score float32
	for _, tok := range tokens {
		nameHit := strings.Contains(nameLower, tok)
		qualHit := strings.Contains(qualLower, tok)
		if !nameHit && !qualHit {
			return 0 // AND semantics: all tokens must match
		}
		if nameHit {
			score += 2.0 // name match is stronger
		}
		if qualHit {
			score += 1.0
		}
	}

	// Boost exact name match
	if nameLower == strings.ToLower(strings.Join(tokens, "")) {
		score += 5.0
	}

	return score
}

// ---------- Stats ----------

// Stats returns aggregate statistics.
func (g *Graph) Stats() Stats {
	g.mu.RLock()
	defer g.mu.RUnlock()

	langSet := make(map[string]bool)
	kindCounts := make(map[NodeKind]int)
	for _, n := range g.nodes {
		if n.Language != "" {
			langSet[n.Language] = true
		}
		kindCounts[n.Kind]++
	}

	edgeKindCounts := make(map[EdgeKind]int)
	for _, e := range g.edges {
		edgeKindCounts[e.Kind]++
	}

	langs := make([]string, 0, len(langSet))
	for l := range langSet {
		langs = append(langs, l)
	}
	sort.Strings(langs)

	return Stats{
		NodeCount:      len(g.nodes),
		EdgeCount:      len(g.edges),
		FileCount:      len(g.byFile),
		Languages:      langs,
		KindCounts:     kindCounts,
		EdgeKindCounts: edgeKindCounts,
	}
}

// ---------- Persistence ----------

// gobGraph is the serializable snapshot of a Graph.
type gobGraph struct {
	Nodes  []*Node
	Edges  []Edge
	NextID uint32
}

// Save serializes the graph to disk. Uses atomic temp+rename for crash safety.
func (g *Graph) Save(path string) error {
	g.mu.RLock()
	snap := gobGraph{
		Nodes:  make([]*Node, 0, len(g.nodes)),
		Edges:  make([]Edge, len(g.edges)),
		NextID: g.nextID.Load(),
	}
	for _, n := range g.nodes {
		snap.Nodes = append(snap.Nodes, n)
	}
	copy(snap.Edges, g.edges)
	g.mu.RUnlock()

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("mkdir: %w", err)
	}

	tmp, err := os.CreateTemp(dir, ".gfg-graph-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp: %w", err)
	}
	tmpName := tmp.Name()

	enc := gob.NewEncoder(tmp)
	if err := enc.Encode(&snap); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return fmt.Errorf("encode: %w", err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("close: %w", err)
	}

	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("rename: %w", err)
	}
	return nil
}

// Load deserializes a graph from disk, replacing the current contents.
func (g *Graph) Load(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open: %w", err)
	}
	defer f.Close()

	var snap gobGraph
	if err := gob.NewDecoder(f).Decode(&snap); err != nil {
		return fmt.Errorf("decode: %w", err)
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	// Reset
	g.nodes = make(map[uint32]*Node, len(snap.Nodes))
	g.byName = make(map[string]uint32, len(snap.Nodes))
	g.byFile = make(map[string][]uint32)
	g.byKind = make(map[NodeKind][]uint32)
	g.forward = make(map[uint32][]Edge)
	g.backward = make(map[uint32][]Edge)
	g.edges = nil

	g.nextID.Store(snap.NextID)

	// Rebuild nodes + indexes
	for _, n := range snap.Nodes {
		g.nodes[n.ID] = n
		g.byName[n.QualifiedName] = n.ID
		g.byFile[n.FilePath] = append(g.byFile[n.FilePath], n.ID)
		g.byKind[n.Kind] = append(g.byKind[n.Kind], n.ID)
	}

	// Rebuild edges + adjacency
	for _, e := range snap.Edges {
		g.forward[e.Source] = append(g.forward[e.Source], e)
		g.backward[e.Target] = append(g.backward[e.Target], e)
	}
	g.edges = snap.Edges

	return nil
}
