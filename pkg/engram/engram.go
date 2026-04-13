// Package engram provides a scratch-engram: session-scoped O(1) pattern
// memory with pre-materialized tree neighborhoods.
//
// When a code pattern is touched, the engram pre-assembles its local tree:
// above (callers, parent scope), beside (siblings in same scope/file),
// and below (callees, contained entities). Subsequent lookups return the
// entire context in O(1) without BFS traversal.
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

	"github.com/vinq1911/go-figure-graph/pkg/graph"
)

// Config controls engram behavior.
type Config struct {
	MaxBuckets   int // max cached patterns (LRU eviction). Default: 4096.
	AboveDepth   int // how far up to pre-fetch callers. Default: 2.
	BesideLimit  int // max sibling nodes. Default: 10.
	BelowDepth   int // how far down to pre-fetch callees. Default: 2.
	MaxNeighbors int // max neighbors per direction. Default: 20.
}

// DefaultConfig returns sensible defaults.
func DefaultConfig() Config {
	return Config{
		MaxBuckets:   4096,
		AboveDepth:   2,
		BesideLimit:  10,
		BelowDepth:   2,
		MaxNeighbors: 20,
	}
}

// Neighbor is a node in the tree neighborhood.
type Neighbor struct {
	NodeID        uint32
	QualifiedName string
	Kind          graph.NodeKind
	Relation      string // "called_by", "calls", "sibling", "parent", "child"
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

// ScratchEngram is a session-scoped O(1) pattern memory.
type ScratchEngram struct {
	mu      sync.RWMutex
	buckets map[uint64]*Bucket // hash(pattern) -> bucket
	order   []uint64           // insertion order for LRU eviction
	graph   *graph.Graph
	cfg     Config
	seed    maphash.Seed
}

// New creates a scratch-engram backed by the given graph.
func New(g *graph.Graph, cfg Config) *ScratchEngram {
	if cfg.MaxBuckets == 0 {
		cfg = DefaultConfig()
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
// The pattern can be a qualified name, file path, or code snippet.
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

	// Cache miss: resolve node, assemble neighborhood
	node := se.graph.NodeByName(pattern)
	if node == nil {
		// Try keyword match as fallback
		results := se.graph.KeywordSearch(pattern, 1)
		if len(results) == 0 {
			return nil
		}
		node = se.graph.Node(results[0].NodeID)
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

	// Assemble neighborhood (read lock already held via graph's internal lock)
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

	// Reinforce on read (upgrade to write lock briefly)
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

func (se *ScratchEngram) assembleAbove(node *graph.Node) []Neighbor {
	var result []Neighbor

	// Callers (backward CALLS edges), BFS up to AboveDepth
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
			if e.Kind == graph.EdgeContains {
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

func (se *ScratchEngram) assembleBeside(node *graph.Node) []Neighbor {
	var result []Neighbor

	// Siblings: same file + same parent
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
		// Same parent = true sibling; same file but different parent = cousin
		rel := "cousin"
		if sibling.ParentName == node.ParentName && node.ParentName != "" {
			rel = "sibling"
		}
		// Prefer siblings over cousins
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

	// Sort: siblings first, then cousins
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

func (se *ScratchEngram) assembleBelow(node *graph.Node) []Neighbor {
	var result []Neighbor

	// Callees (forward CALLS edges), BFS down to BelowDepth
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
			if e.Kind == graph.EdgeContains {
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

	// Find least-recently-hit bucket
	var oldestKey uint64
	var oldestHit int64 = 1<<63 - 1

	for key, b := range se.buckets {
		if b.LastHit < oldestHit {
			oldestHit = b.LastHit
			oldestKey = key
		}
	}

	delete(se.buckets, oldestKey)

	// Remove from order slice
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
	sb.WriteString(itoa(int(b.HitCount)))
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

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
