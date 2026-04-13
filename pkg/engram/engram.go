// Package engram provides a scratch-engram: session-scoped O(1) pattern
// memory with pre-materialized tree neighborhoods.
//
// When a code pattern is touched, the engram pre-assembles its local tree:
// above (callers, parent scope), beside (siblings in same scope/file),
// and below (callees, contained entities). Subsequent lookups return the
// entire context in O(1) without BFS traversal.
//
// The engram is graph-agnostic: it operates on any data source that
// implements the [GraphView] interface. This makes it usable as a
// standalone library independent of any specific graph implementation.
//
// Inspired by DeepSeek Engram (O(1) conditional memory), neuroscience
// engrams (memory traces with neighborhood linking), and CPU cache line
// prefetching (spatial locality).
package engram

import (
	"hash/maphash"
	"sort"
	"strings"
	"sync"
	"time"
)

// ---------- Graph interface (implement this to plug in any graph) ----------

// NodeInfo is a minimal view of a graph node. The engram only needs these
// fields to assemble neighborhoods. Callers provide this via [GraphView].
type NodeInfo struct {
	ID            uint32
	QualifiedName string
	Kind          string // e.g. "Function", "Class", "File" -- opaque to engram
	FilePath      string
	ParentName    string // parent scope name for sibling detection
}

// EdgeInfo is a minimal view of a directed graph edge.
type EdgeInfo struct {
	Source   uint32
	Target   uint32
	Kind     string // e.g. "CALLS", "CONTAINS" -- opaque to engram
}

// GraphView is the read-only interface the engram needs from any graph.
// Implement this to connect the engram to your graph store.
//
// All methods must be safe for concurrent reads. The engram never writes
// to the graph.
type GraphView interface {
	// NodeByName resolves a qualified name to a node, or returns nil.
	NodeByName(qualifiedName string) *NodeInfo

	// Node returns a node by ID, or nil.
	Node(id uint32) *NodeInfo

	// NodesByFile returns all node IDs in the given file.
	NodesByFile(filePath string) []uint32

	// ForwardEdges returns outgoing edges from a node.
	ForwardEdges(id uint32) []EdgeInfo

	// BackwardEdges returns incoming edges to a node.
	BackwardEdges(id uint32) []EdgeInfo

	// Search finds nodes whose name/qualified name matches the query.
	// Returns (nodeID, score) pairs sorted by relevance.
	// Used as fallback when NodeByName misses.
	Search(query string, maxResults int) []SearchHit
}

// SearchHit is a search result from [GraphView.Search].
type SearchHit struct {
	NodeID uint32
	Score  float32
}

// ---------- Config ----------

// Config controls engram behavior.
type Config struct {
	MaxBuckets   int // max cached patterns (LRU eviction). Default: 4096.
	AboveDepth   int // how far up to pre-fetch callers. Default: 2.
	BesideLimit  int // max sibling nodes. Default: 10.
	BelowDepth   int // how far down to pre-fetch callees. Default: 2.
	MaxNeighbors int // max neighbors per direction. Default: 20.

	// ContainsEdge is the edge kind string that represents structural
	// containment (parent-child). Default: "CONTAINS".
	ContainsEdge string
}

// DefaultConfig returns sensible defaults.
func DefaultConfig() Config {
	return Config{
		MaxBuckets:   4096,
		AboveDepth:   2,
		BesideLimit:  10,
		BelowDepth:   2,
		MaxNeighbors: 20,
		ContainsEdge: "CONTAINS",
	}
}

// ---------- Core types ----------

// Neighbor is a node in the tree neighborhood.
type Neighbor struct {
	NodeID        uint32
	QualifiedName string
	Kind          string // node kind (opaque, from graph)
	Relation      string // "called_by", "calls", "sibling", "cousin", "parent", "child"
	Depth         int    // hops from the primary node
}

// Bucket is a pre-materialized context neighborhood around a code pattern.
type Bucket struct {
	Pattern   string     // the code pattern or qualified name
	NodeID    uint32     // primary graph node
	Above     []Neighbor // callers, parent scope, container
	Beside    []Neighbor // siblings in same scope/file
	Below     []Neighbor // callees, contained entities
	Scratch   []string   // session notes, context snippets
	HitCount  uint32     // number of times accessed
	CreatedAt int64      // unix nanoseconds
	LastHit   int64      // unix nanoseconds
}

// ---------- ScratchEngram ----------

// ScratchEngram is a session-scoped O(1) pattern memory with pre-materialized
// tree neighborhoods. Safe for concurrent use.
type ScratchEngram struct {
	mu      sync.RWMutex
	buckets map[uint64]*Bucket
	order   []uint64
	graph   GraphView
	cfg     Config
	seed    maphash.Seed
}

// New creates a scratch-engram backed by the given graph view.
func New(g GraphView, cfg Config) *ScratchEngram {
	if cfg.MaxBuckets == 0 {
		cfg = DefaultConfig()
	}
	if cfg.ContainsEdge == "" {
		cfg.ContainsEdge = "CONTAINS"
	}
	return &ScratchEngram{
		buckets: make(map[uint64]*Bucket, cfg.MaxBuckets),
		order:   make([]uint64, 0, cfg.MaxBuckets),
		graph:   g,
		cfg:     cfg,
		seed:    maphash.MakeSeed(),
	}
}

func (se *ScratchEngram) hash(pattern string) uint64 {
	var h maphash.Hash
	h.SetSeed(se.seed)
	h.WriteString(pattern)
	return h.Sum64()
}

// Touch records a pattern and pre-assembles its tree neighborhood.
// If already cached, increments hit count and returns existing bucket.
// Returns nil if the pattern cannot be resolved to a graph node.
func (se *ScratchEngram) Touch(pattern string) *Bucket {
	key := se.hash(pattern)
	now := time.Now().UnixNano()

	se.mu.Lock()
	defer se.mu.Unlock()

	// Cache hit: reinforce
	if b, ok := se.buckets[key]; ok {
		b.HitCount++
		b.LastHit = now
		return b
	}

	// Cache miss: resolve node
	node := se.graph.NodeByName(pattern)
	if node == nil {
		// Fallback: search
		hits := se.graph.Search(pattern, 1)
		if len(hits) == 0 {
			return nil
		}
		node = se.graph.Node(hits[0].NodeID)
		if node == nil {
			return nil
		}
	}

	b := &Bucket{
		Pattern:   pattern,
		NodeID:    node.ID,
		CreatedAt: now,
		LastHit:   now,
		HitCount:  1,
	}

	// Assemble neighborhood
	b.Above = se.assembleAbove(node)
	b.Beside = se.assembleBeside(node)
	b.Below = se.assembleBelow(node)

	// Evict LRU if full
	se.evictIfNeeded()

	se.buckets[key] = b
	se.order = append(se.order, key)

	return b
}

// Probe returns the cached bucket for a pattern, or nil on miss.
// O(1) lookup. Does not assemble neighborhoods on miss (use Touch for that).
func (se *ScratchEngram) Probe(pattern string) *Bucket {
	key := se.hash(pattern)
	now := time.Now().UnixNano()

	se.mu.RLock()
	b, ok := se.buckets[key]
	se.mu.RUnlock()

	if !ok {
		return nil
	}

	se.mu.Lock()
	b.HitCount++
	b.LastHit = now
	se.mu.Unlock()

	return b
}

// AddScratch appends a context note to an existing bucket.
func (se *ScratchEngram) AddScratch(pattern string, note string) bool {
	key := se.hash(pattern)

	se.mu.Lock()
	defer se.mu.Unlock()

	b, ok := se.buckets[key]
	if !ok {
		return false
	}
	b.Scratch = append(b.Scratch, note)
	return true
}

// Size returns the number of cached buckets.
func (se *ScratchEngram) Size() int {
	se.mu.RLock()
	defer se.mu.RUnlock()
	return len(se.buckets)
}

// Clear discards all buckets (end of session).
func (se *ScratchEngram) Clear() {
	se.mu.Lock()
	defer se.mu.Unlock()
	se.buckets = make(map[uint64]*Bucket, se.cfg.MaxBuckets)
	se.order = se.order[:0]
}

// Buckets returns all cached buckets sorted by hit count (most accessed first).
func (se *ScratchEngram) Buckets() []*Bucket {
	se.mu.RLock()
	defer se.mu.RUnlock()

	out := make([]*Bucket, 0, len(se.buckets))
	for _, b := range se.buckets {
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].HitCount > out[j].HitCount
	})
	return out
}

// ---------- Neighborhood Assembly ----------

func (se *ScratchEngram) assembleAbove(node *NodeInfo) []Neighbor {
	var result []Neighbor

	type entry struct {
		id    uint32
		depth int
	}
	visited := map[uint32]bool{node.ID: true}
	queue := []entry{{node.ID, 0}}

	for len(queue) > 0 && len(result) < se.cfg.MaxNeighbors {
		cur := queue[0]
		queue = queue[1:]

		if cur.depth >= se.cfg.AboveDepth {
			continue
		}

		for _, e := range se.graph.BackwardEdges(cur.id) {
			if visited[e.Source] {
				continue
			}
			visited[e.Source] = true
			caller := se.graph.Node(e.Source)
			if caller == nil {
				continue
			}

			rel := "called_by"
			if e.Kind == se.cfg.ContainsEdge {
				rel = "parent"
			}

			result = append(result, Neighbor{
				NodeID:        caller.ID,
				QualifiedName: caller.QualifiedName,
				Kind:          caller.Kind,
				Relation:      rel,
				Depth:         cur.depth + 1,
			})
			queue = append(queue, entry{caller.ID, cur.depth + 1})
		}
	}

	return result
}

func (se *ScratchEngram) assembleBeside(node *NodeInfo) []Neighbor {
	var result []Neighbor

	fileNodes := se.graph.NodesByFile(node.FilePath)
	for _, id := range fileNodes {
		if id == node.ID {
			continue
		}
		if len(result) >= se.cfg.BesideLimit {
			break
		}
		sibling := se.graph.Node(id)
		if sibling == nil {
			continue
		}
		rel := "cousin"
		if sibling.ParentName == node.ParentName && node.ParentName != "" {
			rel = "sibling"
		}
		if rel == "sibling" || len(result) < se.cfg.BesideLimit {
			result = append(result, Neighbor{
				NodeID:        sibling.ID,
				QualifiedName: sibling.QualifiedName,
				Kind:          sibling.Kind,
				Relation:      rel,
				Depth:         0,
			})
		}
	}

	sort.Slice(result, func(i, j int) bool {
		if result[i].Relation != result[j].Relation {
			return result[i].Relation == "sibling"
		}
		return result[i].QualifiedName < result[j].QualifiedName
	})

	if len(result) > se.cfg.BesideLimit {
		result = result[:se.cfg.BesideLimit]
	}
	return result
}

func (se *ScratchEngram) assembleBelow(node *NodeInfo) []Neighbor {
	var result []Neighbor

	type entry struct {
		id    uint32
		depth int
	}
	visited := map[uint32]bool{node.ID: true}
	queue := []entry{{node.ID, 0}}

	for len(queue) > 0 && len(result) < se.cfg.MaxNeighbors {
		cur := queue[0]
		queue = queue[1:]

		if cur.depth >= se.cfg.BelowDepth {
			continue
		}

		for _, e := range se.graph.ForwardEdges(cur.id) {
			if visited[e.Target] {
				continue
			}
			visited[e.Target] = true
			callee := se.graph.Node(e.Target)
			if callee == nil {
				continue
			}

			rel := "calls"
			if e.Kind == se.cfg.ContainsEdge {
				rel = "child"
			}

			result = append(result, Neighbor{
				NodeID:        callee.ID,
				QualifiedName: callee.QualifiedName,
				Kind:          callee.Kind,
				Relation:      rel,
				Depth:         cur.depth + 1,
			})
			queue = append(queue, entry{callee.ID, cur.depth + 1})
		}
	}

	return result
}

// ---------- Eviction ----------

func (se *ScratchEngram) evictIfNeeded() {
	if len(se.buckets) < se.cfg.MaxBuckets {
		return
	}

	var oldestKey uint64
	var oldestHit int64 = 1<<63 - 1

	for key, b := range se.buckets {
		if b.LastHit < oldestHit {
			oldestHit = b.LastHit
			oldestKey = key
		}
	}

	delete(se.buckets, oldestKey)

	for i, k := range se.order {
		if k == oldestKey {
			se.order = append(se.order[:i], se.order[i+1:]...)
			break
		}
	}
}

// ---------- Formatting ----------

// Summary returns a compact text representation of the bucket for LLM context.
func (b *Bucket) Summary() string {
	var sb strings.Builder

	sb.WriteString(b.Pattern)
	sb.WriteString(" [hits:")
	sb.WriteString(uitoa(b.HitCount))
	sb.WriteString("]\n")

	if len(b.Above) > 0 {
		sb.WriteString("  ABOVE: ")
		for i, n := range b.Above {
			if i > 0 {
				sb.WriteString(", ")
			}
			sb.WriteString(n.QualifiedName)
			sb.WriteString("(")
			sb.WriteString(n.Relation)
			sb.WriteString(")")
		}
		sb.WriteString("\n")
	}

	if len(b.Beside) > 0 {
		sb.WriteString("  BESIDE: ")
		for i, n := range b.Beside {
			if i > 0 {
				sb.WriteString(", ")
			}
			sb.WriteString(n.QualifiedName)
		}
		sb.WriteString("\n")
	}

	if len(b.Below) > 0 {
		sb.WriteString("  BELOW: ")
		for i, n := range b.Below {
			if i > 0 {
				sb.WriteString(", ")
			}
			sb.WriteString(n.QualifiedName)
			sb.WriteString("(")
			sb.WriteString(n.Relation)
			sb.WriteString(")")
		}
		sb.WriteString("\n")
	}

	if len(b.Scratch) > 0 {
		sb.WriteString("  NOTES: ")
		sb.WriteString(strings.Join(b.Scratch, "; "))
		sb.WriteString("\n")
	}

	return sb.String()
}

func uitoa(n uint32) string {
	if n == 0 {
		return "0"
	}
	var buf [10]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
