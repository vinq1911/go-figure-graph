# Architecture

## Overview

go-figure-graph is a five-layer system that combines structural code analysis, scratch-engram pattern memory, associative semantic memory, hierarchical organization, and high-performance IPC into a unified memory substrate for AI coding assistants.

The query pipeline is a cascading fallthrough -- fastest/most-exact first:

```
Query arrives
    │
    ▼
┌──────────────────────────┐
│  Scratch-Engram  O(1)    │  exact pattern hit? → return pre-assembled
│  Hash table of tree      │  neighborhood (above/beside/below)
│  neighborhoods           │
└──────────┬───────────────┘
           │ miss
           ▼
┌──────────────────────────┐
│  Semantic Field  O(log n)│  FHRR partial-cue probe
│  InsaneSearch HNSW       │  fuzzy associative match
└──────────┬───────────────┘
           │ need structure
           ▼
┌──────────────────────────┐
│  Graph Store  O(1)/hop   │  BFS on adjacency lists
│  Adjacency lists + maps  │  impact radius, flows
└──────────────────────────┘
```

Full system architecture:

```
                    ┌─────────────────────┐
                    │  MCP Clients        │
                    │  (Claude, Cursor,   │
                    │   Windsurf, Zed)    │
                    └─────────┬───────────┘
                              │ stdio MCP
                    ┌─────────▼───────────┐
                    │  MCP Server         │
                    │  Tool dispatch      │
                    │  Session state      │
                    └─────────┬───────────┘
                              │
       ┌──────────────────────┼──────────────────────┐
       │                      │                      │
┌──────▼──────────┐ ┌────────▼────────┐ ┌───────────▼──────────┐
│  Palace Layer   │ │  Graph Layer    │ │  Temporal Layer      │
│                 │ │                 │ │                      │
│  Wings/Rooms    │ │  Adjacency list │ │  Validity windows    │
│  AAAK compress  │ │  Pure Go maps   │ │  Fact versioning     │
│  L0-L3 loading  │ │  BFS traversal  │ │  Staleness detect    │
└──────┬──────────┘ └────────┬────────┘ └───────────┬──────────┘
       │                     │                      │
       └─────────────────────┼──────────────────────┘
                             │
                   ┌─────────▼───────────┐
                   │  Scratch-Engram     │
                   │                     │
                   │  O(1) hash buckets  │
                   │  Tree neighborhoods │
                   │  Session-scoped     │
                   │  above/beside/below │
                   └─────────┬───────────┘
                             │
                   ┌─────────▼───────────┐
                   │  Semantic Field     │
                   │  (InsaneSearch)     │
                   │                     │
                   │  FHRR D=16384      │
                   │  HNSW index        │
                   │  Decay/Reinforce   │
                   │  Associative probe │
                   └─────────┬───────────┘
                             │
                   ┌─────────▼───────────┐
                   │  IPC Layer          │
                   │  (fragmind-pigeon)  │
                   │                     │
                   │  SPSC rings (shm)  │
                   │  LOA zero-copy     │
                   │  COI routing       │
                   │  QUIC gossip       │
                   └─────────────────────┘
```

## Layer Details

### Layer 1: Graph Store

Native Go in-memory graph with adjacency lists. Pure Go, zero CGo, zero SQL overhead.

**Entities:**

```go
type Node struct {
    ID            uint32
    QualifiedName string    // e.g. "pkg/auth.Validate"
    Name          string    // e.g. "Validate"
    Kind          NodeKind  // File, Class, Function, Type, Test, ...
    FilePath      string
    LineStart     int
    LineEnd       int
    Language      string
    ParentName    string
    Params        string    // serialized parameter list
    ReturnType    string
    IsTest        bool
    FileHash      string    // SHA256 for incremental update
    Extra         map[string]string // extension metadata
}

type Edge struct {
    Source uint32   // node ID
    Target uint32   // node ID
    Kind   EdgeKind
    Weight float32
}
```

**Internal storage:**

```go
type Graph struct {
    mu    sync.RWMutex

    nodes map[uint32]*Node              // id -> node
    byName map[string]uint32            // qualified_name -> id
    byFile map[string][]uint32          // file_path -> node ids
    byKind map[NodeKind][]uint32        // kind -> node ids

    forward  map[uint32][]Edge          // node -> outgoing edges
    backward map[uint32][]Edge          // node -> incoming edges

    nextID uint32
}
```

**Edge kinds and weights:**

| Kind | Weight | Meaning |
|------|--------|---------|
| CALLS | 1.0 | Function invocation |
| IMPORTS_FROM | 0.5 | Module import |
| INHERITS | 0.8 | Class inheritance |
| IMPLEMENTS | 0.7 | Interface implementation |
| CONTAINS | 0.3 | Structural containment |
| TESTED_BY | 0.4 | Test coverage |
| DEPENDS_ON | 0.6 | Dependency reference |
| REFERENCES | 0.3 | Generic reference |

**Query patterns (all direct map/slice traversal, no SQL):**

- **Impact radius** -- BFS on forward+backward adjacency lists with depth limit
- **Execution flows** -- BFS from entry points (main, handlers, tests) with max depth 15
- **Community detection** -- Leiden algorithm operates directly on adjacency lists
- **Change detection** -- git diff line ranges matched against byFile index
- **Lookup** -- O(1) by ID, by qualified name, or by file path

**Persistence:** gob serialization to disk. Atomic write (temp + rename). Source of truth is always the source code -- the serialized graph is a rebuild cache.

### Layer 1b: Scratch-Engram

Session-scoped O(1) pattern memory with pre-materialized tree neighborhoods.

**Core idea:** When a developer touches `auth.Validate(ctx, token)`, don't just cache that pattern — pre-assemble the entire local tree: who calls it, what's beside it, what it calls. Next time anything in that neighborhood surfaces, the entire context is already assembled.

```go
type ScratchEngram struct {
    mu      sync.RWMutex
    buckets map[uint64]*Bucket   // hash(pattern) -> bucket
    graph   *graph.Graph         // for neighborhood assembly
}

type Bucket struct {
    Pattern   string             // the code pattern that was touched
    NodeID    uint32             // primary graph node
    Above     []Neighbor         // callers, parent scope, container
    Beside    []Neighbor         // siblings in same scope/file/community
    Below     []Neighbor         // callees, contained entities
    Scratch   []string           // session notes, context snippets
    HitCount  uint32             // reinforcement counter
    CreatedAt int64              // unix ns
    LastHit   int64              // unix ns
}

type Neighbor struct {
    NodeID        uint32
    QualifiedName string
    Kind          graph.NodeKind
    Relation      string         // "calls", "called_by", "sibling", "contains"
}
```

**Neighborhood assembly (on first touch):**

```
Touch("auth.Validate")
  │
  ├─ Above: backward edges from auth.Validate
  │    → handler.HandleLogin (CALLS, depth 1)
  │    → middleware.Auth (CALLS, depth 2)
  │    → auth (CONTAINS, parent scope)
  │
  ├─ Beside: sibling nodes in same file + same parent
  │    → auth.Refresh (same file, same parent)
  │    → auth.Logout (same file, same parent)
  │    → auth.TokenClaims (same file, type)
  │
  └─ Below: forward edges from auth.Validate
       → db.FindUser (CALLS, depth 1)
       → jwt.Parse (CALLS, depth 1)
       → auth.checkExpiry (CALLS, depth 1)
```

**Query cascade:**

```go
func (d *DualStore) Search(query string, k int) []SearchResult {
    // 1. Scratch-engram: O(1) exact pattern hit
    if bucket := d.engram.Probe(query); bucket != nil {
        return bucketToResults(bucket) // instant, full context
    }
    // 2. FHRR probe: O(log n) fuzzy match
    // 3. Keyword search: substring match
    // 4. Merge + return
}
```

**Lifecycle:** Session-scoped. Buckets accumulate during interactive work. HitCount tracks reinforcement (frequently accessed patterns stay hot). Configurable max size with LRU eviction. Discarded on session end or optionally persisted for next session warmup.

### Layer 2: Semantic Field (InsaneSearch)

The associative memory layer. Every graph node also gets a hypervector encoding.

**Encoding strategy:**

```go
// Symbol registry: one random ComplexVec per role and per value
var (
    roleFile   = registry.Symbol(1)  // "which file"
    roleKind   = registry.Symbol(2)  // "what kind of entity"
    roleName   = registry.Symbol(3)  // "entity name"
    roleParent = registry.Symbol(4)  // "parent scope"
    roleLang   = registry.Symbol(5)  // "language"
    roleCalls  = registry.Symbol(6)  // "what it calls"
    // ... more roles as needed
)

// Encode a function node
core := superpose([]ComplexVec{
    bind(roleFile,   hashToVec(node.FilePath)),
    bind(roleKind,   kindVecs[node.Kind]),
    bind(roleName,   hashToVec(node.Name)),
    bind(roleParent, hashToVec(node.ParentName)),
    bind(roleLang,   langVecs[node.Language]),
}, equalWeights)
```

**Retrieval modes:**

1. **Partial cue** -- bind 2-3 roles, probe for matching thoughts
2. **Noisy cue** -- approximate query with phase noise tolerance
3. **Relational** -- unbind a role from a stored thought to recover the filler
4. **Hybrid** -- combine graph traversal (exact) with field probe (fuzzy)

**Decay semantics:**

- `git commit` touching a file -> reinforce all nodes in that file
- Background decay: half-life ~693 seconds (~11.5 min)
- Salience floor: high-salience nodes (core APIs, entry points) persist
- Eviction threshold: activation < 0.001

**Why this beats sentence-transformers:**

- No model loading (sentence-transformers loads ~100 MB model)
- Compositional: you can query by structure, not just semantic similarity
- Reversible: unbind(bind(x,y), y) = x exactly
- Capacity: ~1300 components at D=16384 vs fixed 384-dim neural embedding

### Layer 3: Palace Organization (MemPalace)

Hierarchical compression and context management.

**Hierarchy:**

```
Palace (repository)
  Wing (major area: "backend", "frontend", "infra")
    Room (module/package: "auth", "billing", "api")
      Closet (AAAK compressed summary)
      Drawer (verbatim preserved content)
    Tunnel (cross-wing link for shared modules)
  Hall (shared memory: facts, events, preferences)
```

**Mapping from code-review-graph concepts:**

| code-review-graph | MemPalace | go-figure-graph |
|-------------------|-----------|-----------------|
| Community | Wing or Room | Auto-detected via Leiden, named by dominant patterns |
| Node cluster | Room | File groups within a community |
| Cross-community edge | Tunnel | Explicit cross-wing connection |
| Summary table | Closet | AAAK compressed community summary |
| Full node data | Drawer | Preserved for L3 deep-dive |

**AAAK compression:**

AI-readable abbreviation format that achieves ~30x compression:

```
AUTH: login(usr,pwd)->tok | refresh(tok)->tok | validate(tok)->claims
  CALLS: db.FindUser, jwt.Sign, jwt.Verify
  TESTED_BY: auth_test.TestLogin, auth_test.TestRefresh
  RISK: 0.85 (security keywords, high caller count)
```

~120 tokens vs ~3600 tokens for full node details.

**Layered loading protocol:**

```
L0 (always, ~50 tokens):
  repo=go-figure-graph lang=go,ts modules=12 files=847
  entry_points=cmd/gfg,cmd/gfg-mcp
  tech=sqlite,treesitter,fhrr,mcp

L1 (always, ~120 tokens):
  AAAK closet summaries for all wings

L2 (on-demand, ~200-500 tokens):
  Specific room context when topic detected
  Includes edges to/from other rooms

L3 (explicit request, variable):
  Full node details, source snippets, flow paths
```

### Layer 4: IPC (fragmind-pigeon)

Multi-agent coordination via shared memory.

**Use cases:**

1. **Multi-Claude sessions** working on same repo -- graph updates propagate instantly
2. **Agent specialization** -- reviewer agent, architect agent, debugger agent share the semantic field
3. **Large tensor transfer** -- hypervectors (128 KiB at D=16384) via LOA zero-copy

**COI mapping:**

```
ConceptID encoding for code entities:
  Bits 63-48: repository ID (16 bits, supports 65K repos)
  Bits 47-32: community/wing ID (16 bits)
  Bits 31-16: file hash prefix (16 bits)
  Bits 15-0:  node type + sequence (16 bits)

ConceptBits controls subscription granularity:
  16 bits: subscribe to entire repository
  32 bits: subscribe to community/wing
  48 bits: subscribe to specific file
  64 bits: subscribe to specific node
```

**Message flow:**

```
Agent A modifies file auth.go
  -> parser re-parses, produces new nodes/edges
  -> graph store updates SQLite
  -> semantic field updates hypervectors
  -> pigeon publishes to COI(repo=X, community=auth)
  -> Agent B (subscribed to auth wing) receives update
  -> Agent B's local field reinforces affected thoughts
```

### Layer 5: Temporal Knowledge Graph

Tracks fact validity over time.

```go
type TemporalFact struct {
    Subject   string  // "pkg/auth.Validate"
    Predicate string  // "CALLS"
    Object    string  // "pkg/db.FindUser"
    ValidFrom int64   // unix nanoseconds
    ValidTo   int64   // 0 = still valid
    Confidence float32
}
```

**Queries:**

- "What did auth.Validate call last week?" -- temporal range query
- "When did this dependency change?" -- history traversal
- "Is this edge still valid?" -- staleness detection before presenting to LLM

## Data Flow: Build Pipeline

```
Source files on disk
    |
    v
Language detection (extension -> lang map)
    |
    v
tree-sitter AST parse (per-language grammar)
    |
    v
Node/Edge extraction (recursive AST walk)
    |
    v
Scope resolution (imports, parent scopes)
    |
    v
+---> Native graph store (nodes, edges, adjacency lists)
|
+---> Semantic field (FHRR encode, HNSW insert)
|
+---> Palace organization (community detect, AAAK compress)
    |
    v
Post-processing:
  - Execution flow tracing (BFS from entry points)
  - Community detection (Leiden algorithm)
  - Risk scoring (multi-factor)
  - Temporal fact insertion
```

## Data Flow: Query Pipeline

```
MCP tool call (e.g. get_minimal_context)
    |
    v
Palace L0+L1 (always loaded, ~170 tokens)
    |
    v
Intent detection (from tool call history)
    |
    v
If topic identified:
    Palace L2 (room-level context)
    |
    v
    Semantic field probe (FHRR partial cue)
    |
    v
    Graph traversal (impact radius, flows)
    |
    v
    Merge + deduplicate results
    |
    v
    AAAK compress response
    |
    v
Return to MCP client
```

## Concurrency Model

- **Graph store:** RWMutex -- concurrent readers, serialized writers
- **Semantic field:** RWMutex on entries, separate HNSW lock (probe is read-only)
- **Palace cache:** Read-mostly, invalidated on graph updates
- **Pigeon IPC:** Lock-free SPSC rings (one per fragment pair)
- **Background tasks:** goroutines for decay, watch mode (file system), gossip

## Security

- No SQL injection surface (no SQL)
- Control character sanitization on all user-supplied strings
- Subprocess timeouts on git operations
- No network access required (embeddings are local FHRR, not cloud)
- MCP stdio transport (no port exposure)
