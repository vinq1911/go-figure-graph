# Integration Spec: InsaneSearch + fragmind-pigeon + MemPalace

How the three exotic memory substrates integrate with the core code graph.

## 1. InsaneSearch Integration

### Import Strategy

InsaneSearch lives at `~/Projects/InsaneSearch`. Two options:

**Option A: Go module dependency (preferred)**
```
require github.com/vinq1911/insanesearch v0.x.x
```
Import the core types directly. InsaneSearch is stdlib-only (plus HNSW), so no transitive dependency issues.

**Option B: Embed as internal package**
Copy `vec.go`, `thought.go`, `store.go`, `hnsw_adapter.go` into `internal/field/`. Only if we need to fork behavior significantly.

### Type Mapping

```go
// graph node -> InsaneSearch thought
func NodeToThought(node *graph.Node, reg *field.SymbolRegistry) *insane.Thought {
    core := insane.Superpose(
        []insane.ComplexVec{
            insane.Bind(reg.Symbol(RoleFile),   reg.HashVec(node.FilePath)),
            insane.Bind(reg.Symbol(RoleKind),   reg.KindVec(node.Kind)),
            insane.Bind(reg.Symbol(RoleName),   reg.HashVec(node.Name)),
            insane.Bind(reg.Symbol(RoleParent), reg.HashVec(node.ParentName)),
            insane.Bind(reg.Symbol(RoleLang),   reg.LangVec(node.Language)),
        },
        []float32{1.0, 1.0, 1.0, 0.8, 0.5},
    )

    return &insane.Thought{
        ModalityMask: insane.ModalitySynthetic,
        NamespaceID:  repoNamespaceID,
        SourceID:     uint64(node.ID),
        SemanticCore: core,
        Salience:     nodeSalience(node), // entry points = 1.0, leaf fns = 0.3
        Confidence:   1.0,                // parser output is deterministic
    }
}
```

### Salience Assignment

| Node characteristic | Salience |
|---------------------|----------|
| Entry point (main, handler, test) | 1.0 |
| Exported API (public function/type) | 0.8 |
| Internal utility | 0.5 |
| Private helper | 0.3 |
| Constant/enum value | 0.2 |

High-salience nodes persist through decay (floor = salience * 0.05). Low-salience nodes evict naturally.

### Dual-Write Protocol

```go
func (s *DualStore) StoreFileNodesEdges(filePath string, nodes []graph.Node, edges []graph.Edge) error {
    // 1. Graph store (atomic per file)
    if err := s.graph.ReplaceFile(filePath, nodes, edges); err != nil {
        return err
    }

    // 2. Semantic field (batch insert)
    for _, node := range nodes {
        thought := NodeToThought(&node, s.registry)
        s.field.Store(thought)
    }

    // 3. Reinforce existing thoughts for this file (if update, not new)
    s.field.ReinforceBySource(filePath, 0.5)

    return nil
}
```

### Probe Pipeline

```go
func (s *DualStore) Search(query string, k int) []SearchResult {
    // 1. Build partial cue from query
    cue := s.buildCue(query) // parse query into role-filler bindings

    // 2. FHRR probe
    fieldResults := s.field.Probe(cue, k*2)

    // 3. Keyword probe (substring match on graph indexes)
    keywordResults := s.graph.KeywordSearch(query, k*2)

    // 4. RRF merge (k=60)
    merged := reciprocalRankFusion(fieldResults, keywordResults, 60)

    // 5. Return top-k
    return merged[:min(k, len(merged))]
}
```

### Cue Construction

Parse natural language queries into partial FHRR cues:

```go
func (s *DualStore) buildCue(query string) insane.ComplexVec {
    var vecs []insane.ComplexVec
    var weights []float32

    // Detect kind hints
    if looksLikeFunction(query) {  // snake_case, parens
        vecs = append(vecs, insane.Bind(s.reg.Symbol(RoleKind), s.reg.KindVec(graph.KindFunction)))
        weights = append(weights, 1.5)
    }
    if looksLikeClass(query) {     // PascalCase
        vecs = append(vecs, insane.Bind(s.reg.Symbol(RoleKind), s.reg.KindVec(graph.KindClass)))
        weights = append(weights, 1.5)
    }

    // Extract name tokens
    for _, token := range tokenize(query) {
        vecs = append(vecs, insane.Bind(s.reg.Symbol(RoleName), s.reg.HashVec(token)))
        weights = append(weights, 1.0)
    }

    // Language hints
    if lang := detectLanguageHint(query); lang != "" {
        vecs = append(vecs, insane.Bind(s.reg.Symbol(RoleLang), s.reg.LangVec(lang)))
        weights = append(weights, 0.8)
    }

    return insane.Superpose(vecs, weights)
}
```

### Decay and Reinforcement Events

```
Event                          Action
-----------------------------------------------
git commit (file touched)      reinforce(file nodes, +0.5)
MCP tool call (node accessed)  reinforce(node, +0.3)
gfg update (file re-parsed)   reinforce(file nodes, +0.8)
background tick (every 10s)    decay(now) -> evict eligible
gfg build (full rebuild)       store all (activation=1.0)
```

---

## 2. fragmind-pigeon Integration

### Import Strategy

```
require github.com/vinq1911/fragmind v0.x.x
```

Import `pkg/fragpigeon` for the client library. The pigeon daemon runs as a separate process.

### Architecture: Optional IPC Layer

```
Single-agent mode (default):
  gfg-mcp <-> DualStore (graph + field, in-process)

Multi-agent mode (with pigeon):
  gfg-mcp[A] <-> DualStore <-> pigeon daemon <-> DualStore <-> gfg-mcp[B]
                     |                                 |
                     v                                 v
                 graph[A].gob                      graph[B].gob
                 (local cache, synced via pigeon)
```

### COI Concept Encoding

Map code entities to pigeon concept IDs:

```go
// ConceptID layout (64 bits):
//   [63:48] repo hash (16 bits)
//   [47:32] community ID (16 bits)
//   [31:16] file path hash (16 bits)
//   [15:0]  node sequence (16 bits)

func NodeConceptID(repoID uint16, communityID uint16, fileHash uint16, nodeSeq uint16) uint64 {
    return uint64(repoID)<<48 |
           uint64(communityID)<<32 |
           uint64(fileHash)<<16 |
           uint64(nodeSeq)
}

// Subscription granularity via ConceptBits:
//   16 bits -> whole repo
//   32 bits -> specific community/wing
//   48 bits -> specific file
//   64 bits -> specific node
```

### Message Types

```go
const (
    SchemaGraphUpdate  uint16 = 100  // nodes/edges changed
    SchemaFieldSync    uint16 = 101  // hypervector update (via LOA)
    SchemaDecayEvent   uint16 = 102  // decay/reinforce notification
    SchemaPalaceInval  uint16 = 103  // palace cache invalidation
)
```

### Graph Update Publication

When a file is re-parsed:

```go
func (s *IPCStore) publishUpdate(filePath string, nodes []graph.Node, edges []graph.Edge) {
    if s.pigeon == nil {
        return // single-agent mode
    }

    // Encode update as compact message
    payload := encodeGraphUpdate(filePath, nodes, edges)

    if len(payload) <= ringSlotSize-64 {
        // Small update: direct ring write
        hdr := fragpigeon.Header{
            Kind:      fragpigeon.KindShare,
            ConceptID: fileConceptID(filePath),
            ConceptBits: 48, // file-level
            SchemaID:  SchemaGraphUpdate,
        }
        s.pigeon.OutRing.TryWrite(hdr, payload)
    } else {
        // Large update: LOA
        ref, ok := fragpigeon.WriteLOA(s.pigeon.OutRing, s.loa, hdr, payload, s.fragID)
        if !ok {
            // Backpressure: log and retry later
        }
    }
}
```

### Hypervector Sync via LOA

At D=16384, each ComplexVec is 128 KiB. This fits perfectly in a single LOA slot (default 64 KB slot size, use 2-slot multi-slot allocation or increase slot size to 128 KB).

```go
func (s *IPCStore) publishFieldUpdate(thoughtID uint64, core insane.ComplexVec) {
    if s.pigeon == nil {
        return
    }

    // Unsafe view: ComplexVec -> []byte (zero copy locally)
    data := unsafe.Slice((*byte)(unsafe.Pointer(&core[0])), len(core)*8)

    hdr := fragpigeon.Header{
        Kind:      fragpigeon.KindShare,
        SchemaID:  SchemaFieldSync,
        ConceptID: thoughtConceptID(thoughtID),
        Flags:     fragpigeon.FlagLOAPtr,
    }
    fragpigeon.WriteLOA(s.pigeon.OutRing, s.loa, hdr, data, s.fragID)
}
```

### Receive Loop

Each agent runs a goroutine consuming pigeon messages:

```go
func (s *IPCStore) receiveLoop() {
    for {
        msg, err := s.pigeon.InRing.Read(true) // blocking
        if err != nil {
            break
        }

        switch msg.Header.SchemaID {
        case SchemaGraphUpdate:
            filePath, nodes, edges := decodeGraphUpdate(msg.Payload)
            s.graph.ReplaceFile(filePath, nodes, edges)

        case SchemaFieldSync:
            data, ref := fragpigeon.ReadLOA(s.pigeon.InRing, s.loa, true)
            thought := decodeThought(data)
            s.field.Store(thought)
            s.loa.Release(ref)

        case SchemaDecayEvent:
            thoughtID, amount := decodeReinforce(msg.Payload)
            s.field.Reinforce(thoughtID, amount)

        case SchemaPalaceInval:
            wing := decodePalaceInval(msg.Payload)
            s.palace.InvalidateWing(wing)
        }
    }
}
```

---

## 3. MemPalace Integration

### Palace as a Cache Layer

The palace is a read-through cache over the graph + field:

```go
type Palace struct {
    mu      sync.RWMutex
    wings   map[string]*Wing       // community name -> wing
    halls   map[string]*Hall       // shared fact categories
    l0      []byte                 // cached L0 (repo identity)
    l1      []byte                 // cached L1 (AAAK summaries)
    graph   *graph.Store           // backing graph
    field   *insane.Store          // backing field
    dirty   bool                   // invalidated by graph update
}

type Wing struct {
    Name      string
    Rooms     map[string]*Room     // module/package -> room
    Tunnels   []string             // cross-wing connections
    Summary   string               // AAAK compressed
}

type Room struct {
    Name      string
    Files     []string
    NodeCount int
    Closet    string               // AAAK compressed summary
    Drawer    []byte               // verbatim preserved (lazy-loaded)
}

type Hall struct {
    Category  string               // "facts", "events", "preferences"
    Entries   []HallEntry
}
```

### AAAK Compression Engine

```go
func CompressToAAAK(nodes []graph.Node, edges []graph.Edge) string {
    var buf strings.Builder

    // Group by file
    byFile := groupByFile(nodes)
    for filePath, fileNodes := range byFile {
        buf.WriteString(abbreviateFile(filePath))
        buf.WriteString(": ")

        // Function signatures (abbreviated)
        for _, n := range fileNodes {
            if n.Kind == graph.KindFunction {
                buf.WriteString(abbreviateName(n.Name))
                if n.Params != "" {
                    buf.WriteString("(")
                    buf.WriteString(abbreviateParams(n.Params))
                    buf.WriteString(")")
                }
                if n.ReturnType != "" {
                    buf.WriteString("->")
                    buf.WriteString(abbreviateType(n.ReturnType))
                }
                buf.WriteString(" | ")
            }
        }
        buf.WriteString("\n")

        // Key edges
        fileEdges := filterEdges(edges, filePath)
        if calls := filterByKind(fileEdges, graph.EdgeCalls); len(calls) > 0 {
            buf.WriteString("  CALLS: ")
            buf.WriteString(abbreviateTargets(calls))
            buf.WriteString("\n")
        }
        if tests := filterByKind(fileEdges, graph.EdgeTestedBy); len(tests) > 0 {
            buf.WriteString("  TESTED_BY: ")
            buf.WriteString(abbreviateTargets(tests))
            buf.WriteString("\n")
        }
    }

    return buf.String()
}
```

### L0-L3 Generation

```go
func (p *Palace) GenerateL0() string {
    stats := p.graph.Stats()
    return fmt.Sprintf(
        "repo=%s lang=%s modules=%d files=%d entries=%s tech=%s",
        p.repoName,
        strings.Join(stats.Languages, ","),
        stats.CommunityCount,
        stats.FileCount,
        strings.Join(stats.EntryPoints, ","),
        strings.Join(stats.TechStack, ","),
    )
}

func (p *Palace) GenerateL1() string {
    var buf strings.Builder
    for _, wing := range p.wings {
        buf.WriteString(wing.Summary) // pre-computed AAAK
        buf.WriteString("\n")
    }
    return buf.String()
}

func (p *Palace) GenerateL2(topic string) string {
    // 1. Identify relevant wing via field probe
    cue := p.field.BuildCue(topic)
    results := p.field.Probe(cue, 10)

    // 2. Find the room(s) these results belong to
    rooms := p.findRooms(results)

    // 3. Return room-level context
    var buf strings.Builder
    for _, room := range rooms {
        buf.WriteString(room.Closet) // AAAK compressed
        // Plus edges to/from other rooms
        tunnels := p.findTunnels(room)
        if len(tunnels) > 0 {
            buf.WriteString("  CONNECTS: ")
            buf.WriteString(strings.Join(tunnels, ", "))
            buf.WriteString("\n")
        }
    }
    return buf.String()
}

func (p *Palace) GenerateL3(nodeIDs []int64) string {
    // Full node details from graph
    var buf strings.Builder
    for _, id := range nodeIDs {
        node := p.graph.GetNode(id)
        edges := p.graph.GetEdgesFor(node.QualifiedName)
        buf.WriteString(formatFullNode(node, edges))
    }
    return buf.String()
}
```

### Temporal Knowledge Graph

```go
type TemporalStore struct {
    mu    sync.RWMutex
    facts []TemporalFact
    // Indexes for fast lookup
    bySubject   map[string][]int  // subject -> fact indices
    byPredicate map[string][]int  // predicate -> fact indices
}

type TemporalFact struct {
    ID         uint64
    Subject    string   // qualified name
    Predicate  string   // edge kind
    Object     string   // qualified name
    ValidFrom  int64    // unix nanoseconds
    ValidTo    int64    // 0 = current
    Confidence float32
    Source     string   // "parser", "git", "user"
}

// Record a new fact (invalidates any existing open fact with same triple)
func (t *TemporalStore) Assert(subject, predicate, object string, now int64) {
    t.mu.Lock()
    defer t.mu.Unlock()
    // Invalidate existing open facts
    for _, idx := range t.bySubject[subject] {
        f := &t.facts[idx]
        if f.Predicate == predicate && f.Object == object && f.ValidTo == 0 {
            f.ValidTo = now
        }
    }
    // Insert new open fact
    t.insertLocked(TemporalFact{
        Subject: subject, Predicate: predicate, Object: object,
        ValidFrom: now, Confidence: 1.0, Source: "parser",
    })
}

// Query: what did X call at time T?
func (t *TemporalStore) QueryAt(subject, predicate string, atTime int64) []TemporalFact {
    t.mu.RLock()
    defer t.mu.RUnlock()
    var results []TemporalFact
    for _, idx := range t.bySubject[subject] {
        f := t.facts[idx]
        if f.Predicate == predicate && f.ValidFrom <= atTime && (f.ValidTo == 0 || f.ValidTo > atTime) {
            results = append(results, f)
        }
    }
    return results
}

// Query: when did this relationship change?
func (t *TemporalStore) History(subject, predicate, object string) []TemporalFact {
    t.mu.RLock()
    defer t.mu.RUnlock()
    var results []TemporalFact
    for _, idx := range t.bySubject[subject] {
        f := t.facts[idx]
        if f.Predicate == predicate && f.Object == object {
            results = append(results, f)
        }
    }
    return results
}
```

---

## 4. Cross-Cutting Concerns

### Atomic Updates

All three stores (graph, field, palace) must stay consistent:

```go
type DualStore struct {
    graph    *graph.Store
    field    *insane.Store
    palace   *Palace
    temporal *TemporalStore
    ipc      *IPCStore      // nil in single-agent mode
}

func (d *DualStore) UpdateFile(filePath string, nodes []graph.Node, edges []graph.Edge) error {
    now := time.Now().UnixNano()

    // 1. Graph (atomic file replace under write lock)
    if err := d.graph.ReplaceFile(filePath, nodes, edges); err != nil {
        return err
    }

    // 2. Temporal (record edge changes)
    oldEdges := d.temporal.CurrentEdges(filePath)
    d.temporal.RecordDiff(oldEdges, edges, now)

    // 3. Semantic field (upsert thoughts)
    for _, node := range nodes {
        thought := NodeToThought(&node, d.registry)
        d.field.Store(thought)
    }

    // 4. Palace invalidation
    d.palace.InvalidateFile(filePath)

    // 5. IPC publication (if multi-agent)
    if d.ipc != nil {
        d.ipc.PublishUpdate(filePath, nodes, edges)
    }

    return nil
}
```

### Configuration

```go
type Config struct {
    // Graph
    DBPath     string   `env:"GFG_DB_PATH" default:".go-figure-graph/graph.db"`
    WALMode    bool     `env:"GFG_WAL_MODE" default:"true"`

    // Field (InsaneSearch)
    FieldD         int  `env:"GFG_FIELD_D" default:"16384"`
    DecayHalfLife  float64 `env:"GFG_DECAY_HALFLIFE" default:"693.0"` // seconds
    DecayInterval  int  `env:"GFG_DECAY_INTERVAL" default:"10"`      // seconds
    HNSWm          int  `env:"GFG_HNSW_M" default:"32"`
    HNSWefBuild    int  `env:"GFG_HNSW_EF_BUILD" default:"200"`
    HNSWefSearch   int  `env:"GFG_HNSW_EF_SEARCH" default:"128"`

    // Palace
    AAAKMaxTokens  int  `env:"GFG_AAAK_MAX_TOKENS" default:"120"`

    // IPC (fragmind)
    PigeonSocket   string `env:"FM_PIGEON_SOCK" default:""`  // empty = disabled
    LOAShmPath     string `env:"FM_LOA_SHM_PATH" default:""`
    LOASlots       int    `env:"FM_LOA_SLOTS" default:"4096"`
    LOASlotSize    int    `env:"FM_LOA_SLOT_SIZE" default:"131072"` // 128 KiB for ComplexVec

    // Analysis
    MaxImpactNodes int `env:"GFG_MAX_IMPACT_NODES" default:"500"`
    MaxImpactDepth int `env:"GFG_MAX_IMPACT_DEPTH" default:"2"`
    MaxBFSDepth    int `env:"GFG_MAX_BFS_DEPTH" default:"15"`
    MaxSearchResults int `env:"GFG_MAX_SEARCH_RESULTS" default:"20"`

    // Parser
    MaxParseWorkers int `env:"GFG_MAX_PARSE_WORKERS" default:"0"` // 0 = runtime.NumCPU()
}
```

### Error Handling

All cross-store operations use a best-effort strategy:
- Graph write failure = hard error (abort)
- Field write failure = log warning, continue (graph is source of truth)
- Palace invalidation failure = log warning, continue (cache will rebuild)
- IPC publication failure = log warning, continue (other agents will catch up on next full sync)
