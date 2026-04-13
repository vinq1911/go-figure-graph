// Package field integrates InsaneSearch's FHRR semantic memory with the
// code knowledge graph. Every graph node gets a dual representation as a
// hypervector in the semantic field, enabling associative retrieval via
// partial cues, noisy queries, and relational unbinding.
//
// The Field wraps an InsaneSearch Store + a SymbolRegistry, providing:
//   - Index: encode a graph node as an FHRR Thought and insert it
//   - Search: build a partial cue from a query string and probe the field
//   - Reinforce/Decay: manage thought activation lifecycle
package field

import (
	"sync"
	"time"

	is "github.com/vinq1911/insanesearch"

	"github.com/vinq1911/go-figure-graph/pkg/graph"
)

// Field is the semantic memory layer over the code knowledge graph.
// Thread-safe for concurrent reads and writes.
type Field struct {
	store *is.Store
	reg   *Registry

	mu         sync.RWMutex
	nodeToThought map[uint32]uint64 // graph node ID -> thought ID
	thoughtToNode map[uint64]uint32 // thought ID -> graph node ID
}

// New creates a Field with default InsaneSearch configuration.
func New() *Field {
	return NewWithConfig(is.DefaultStoreConfig(), 42)
}

// NewWithConfig creates a Field with custom HNSW and registry settings.
func NewWithConfig(cfg is.StoreConfig, registrySeed int64) *Field {
	return &Field{
		store:         is.NewStoreWithConfig(cfg),
		reg:           NewRegistry(registrySeed),
		nodeToThought: make(map[uint32]uint64),
		thoughtToNode: make(map[uint64]uint32),
	}
}

// Index encodes a graph node as an FHRR Thought and inserts it into the field.
// If the node was previously indexed, the old thought is replaced.
func (f *Field) Index(node *graph.Node) uint64 {
	thought := Encode(node, f.reg)
	thought.NamespaceID = 1 // single namespace for now

	tid := f.store.Insert(thought)

	f.mu.Lock()
	// Remove old mapping if re-indexing
	if oldTID, ok := f.nodeToThought[node.ID]; ok {
		delete(f.thoughtToNode, oldTID)
	}
	f.nodeToThought[node.ID] = tid
	f.thoughtToNode[tid] = node.ID
	f.mu.Unlock()

	return tid
}

// IndexBatch encodes and inserts multiple graph nodes.
func (f *Field) IndexBatch(nodes []*graph.Node) {
	for _, n := range nodes {
		f.Index(n)
	}
}

// Search builds a partial FHRR cue from the query and probes the field.
// Returns results as graph.SearchResult (node IDs + scores) for compatibility
// with the graph's KeywordSearch return type.
func (f *Field) Search(query string, k int) []graph.SearchResult {
	cue := BuildCue(query, f.reg)

	// Check if cue is zero (no meaningful query)
	var zero is.ComplexVec
	if cue == zero {
		return nil
	}

	probeResults := f.store.Probe(cue, k)

	f.mu.RLock()
	defer f.mu.RUnlock()

	var results []graph.SearchResult
	for _, pr := range probeResults {
		if nodeID, ok := f.thoughtToNode[pr.ThoughtID]; ok {
			results = append(results, graph.SearchResult{
				NodeID: nodeID,
				Score:  pr.Score,
			})
		}
	}
	return results
}

// Reinforce boosts the activation of a thought associated with a graph node.
func (f *Field) Reinforce(nodeID uint32, amount float32) bool {
	f.mu.RLock()
	tid, ok := f.nodeToThought[nodeID]
	f.mu.RUnlock()
	if !ok {
		return false
	}
	return f.store.ReinforceThought(tid, amount)
}

// ReinforceFile boosts activation for all thoughts in a set of node IDs.
func (f *Field) ReinforceFile(nodeIDs []uint32, amount float32) {
	for _, nid := range nodeIDs {
		f.Reinforce(nid, amount)
	}
}

// RunDecay applies the exponential decay law to all thoughts.
func (f *Field) RunDecay() int {
	return f.store.Decay(time.Now().UnixNano())
}

// RunEvict removes thoughts that have decayed below the eviction threshold.
func (f *Field) RunEvict() int {
	evicted := f.store.Evict(time.Now().UnixNano())
	// Note: ID mappings for evicted thoughts become stale.
	// They'll be cleaned up on next Index or remain as harmless dangling entries.
	return evicted
}

// Size returns the number of indexed thoughts.
func (f *Field) Size() int {
	return f.store.Size()
}

// Registry returns the field's symbol registry (for external cue building).
func (f *Field) Registry() *Registry {
	return f.reg
}
