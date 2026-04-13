# scratch-engram

Session-scoped O(1) pattern memory with pre-materialized tree neighborhoods.

## What it does

When a code pattern is touched, the engram pre-assembles its entire local tree context:

```
Touch("auth.Validate")

  ABOVE: handler.HandleLogin(called_by)       ← who calls it
  BESIDE: auth.Refresh, auth.Logout           ← siblings in same scope
  BELOW: db.FindUser, db.CheckPassword,       ← what it calls
         jwt.Parse
```

Next time anything in that neighborhood surfaces, the context is already assembled -- no BFS, no search, just an O(1) hash lookup.

## Why

AI coding assistants repeatedly traverse the same code neighborhoods during a session. The scratch-engram eliminates redundant graph traversals by caching pre-assembled tree neighborhoods around hot patterns.

Like CPU cache lines: touch one entity, get the surrounding tree pre-loaded.

## Usage

The engram is graph-agnostic. Implement the `GraphView` interface to connect it to any graph:

```go
import "github.com/vinq1911/go-figure-graph/pkg/engram"

// Implement GraphView for your graph
type myGraph struct { ... }

func (g *myGraph) NodeByName(name string) *engram.NodeInfo { ... }
func (g *myGraph) Node(id uint32) *engram.NodeInfo { ... }
func (g *myGraph) NodesByFile(path string) []uint32 { ... }
func (g *myGraph) ForwardEdges(id uint32) []engram.EdgeInfo { ... }
func (g *myGraph) BackwardEdges(id uint32) []engram.EdgeInfo { ... }
func (g *myGraph) Search(query string, max int) []engram.SearchHit { ... }

// Create engram
se := engram.New(myGraph, engram.DefaultConfig())

// Touch: resolve + pre-assemble neighborhood
bucket := se.Touch("auth.Validate")

// Probe: O(1) cached lookup (nil on miss)
bucket = se.Probe("auth.Validate")

// Read the pre-assembled context
for _, n := range bucket.Above  { /* callers, parent scope */ }
for _, n := range bucket.Beside { /* siblings in same file/scope */ }
for _, n := range bucket.Below  { /* callees, children */ }

// Attach session notes
se.AddScratch("auth.Validate", "handles JWT token validation")

// Get compact text for LLM context injection
fmt.Print(bucket.Summary())
```

## GraphView Interface

```go
type GraphView interface {
    NodeByName(qualifiedName string) *NodeInfo
    Node(id uint32) *NodeInfo
    NodesByFile(filePath string) []uint32
    ForwardEdges(id uint32) []EdgeInfo
    BackwardEdges(id uint32) []EdgeInfo
    Search(query string, maxResults int) []SearchHit
}
```

The engram never writes to the graph. All methods must be safe for concurrent reads.

## go-figure-graph Adapter

If you're using this within go-figure-graph, a ready-made adapter is provided:

```go
import (
    "github.com/vinq1911/go-figure-graph/pkg/engram"
    "github.com/vinq1911/go-figure-graph/pkg/graph"
)

g := graph.New()
// ... populate graph ...

adapter := &engram.GraphAdapter{G: g}
se := engram.New(adapter, engram.DefaultConfig())
```

## Configuration

```go
engram.Config{
    MaxBuckets:   4096,      // max cached patterns (LRU eviction)
    AboveDepth:   2,         // how far up to pre-fetch callers
    BesideLimit:  10,        // max sibling nodes
    BelowDepth:   2,         // how far down to pre-fetch callees
    MaxNeighbors: 20,        // max neighbors per direction
    ContainsEdge: "CONTAINS", // edge kind for structural containment
}
```

## Bucket Structure

```go
type Bucket struct {
    Pattern   string       // the code pattern or qualified name
    NodeID    uint32       // primary graph node
    Above     []Neighbor   // callers, parent scope, container
    Beside    []Neighbor   // siblings in same scope/file
    Below     []Neighbor   // callees, contained entities
    Scratch   []string     // session notes, context snippets
    HitCount  uint32       // reinforcement counter
    CreatedAt int64        // unix nanoseconds
    LastHit   int64        // unix nanoseconds
}
```

## Lifecycle

- **Session-scoped**: buckets accumulate during interactive work
- **Reinforcement**: frequently accessed patterns stay hot (HitCount)
- **LRU eviction**: when MaxBuckets is reached, least-recently-hit bucket is evicted
- **Clear**: discard all buckets at end of session
- **Thread-safe**: all methods are safe for concurrent use

## Inspired by

- [DeepSeek Engram](https://github.com/deepseek-ai/Engram) -- O(1) conditional memory via hash-based N-gram lookup
- Neuroscience engrams -- memory traces with automatic neighborhood linking
- CPU cache line prefetching -- spatial locality optimization

## Zero dependencies

The core engram (`engram.go`) depends only on Go stdlib. The `adapter.go` file imports `pkg/graph` for convenience but is not required for standalone use.
