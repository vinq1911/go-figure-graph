# Design Decisions

Each decision records the choice made, alternatives considered, and rationale. Format: D-NN.

---

## D-01: Go over Python

**Choice:** Rewrite in Go rather than wrapping or extending the Python code-review-graph.

**Alternatives:**
- (a) Python with Cython hot paths
- (b) Rust
- (c) Go

**Rationale:**
- Memory footprint: Go's value types and lack of interpreter overhead yield 10-50 MB vs Python's 100-500 MB
- fragmind-pigeon and InsaneSearch are already Go -- same ecosystem, direct linking
- goroutines + channels are a natural fit for concurrent parse/index/serve
- tree-sitter has mature CGo bindings (go-tree-sitter)
- Rust would add complexity without proportional benefit given the IPC layer is already Go

**Risk:** tree-sitter Go bindings are less battle-tested than Python ones. Mitigated by writing our own thin CGo wrapper if needed.

---

## D-02: FHRR hypervectors over neural embeddings

**Choice:** Use InsaneSearch's FHRR (Fourier Holographic Reduced Representation) complex unit hypervectors at D=16384 for semantic encoding, replacing sentence-transformers.

**Alternatives:**
- (a) sentence-transformers (all-MiniLM-L6-v2, 384-dim)
- (b) Google Gemini embeddings (768-dim, cloud)
- (c) FHRR hypervectors (16384-dim, local algebraic)

**Rationale:**
- No ML model to load (~100 MB saved, no GPU dependency)
- Compositional: encode structure via role-filler binding, not opaque neural compression
- Reversible: unbind recovers components, enabling bidirectional relational queries
- Partial-cue retrieval: probe with 3/8 roles and still find the right thought
- O(log n) via HNSW, same as vector DB but without the external dependency
- ~1300 component capacity at D=16384 is more than enough for code entity attributes

**Risk:** FHRR doesn't capture natural language semantics the way neural embeddings do. Mitigated by encoding structural attributes (file, kind, name, parent, language) which are more predictable than prose.

---

## D-03: Native Go graph store (revised from code-review-graph's SQLite)

**Choice:** Native Go adjacency-list graph with gob serialization to disk. Replaces code-review-graph's SQLite approach.

**Alternatives considered:**
- (a) SQLite with CTE queries (what code-review-graph uses)
- (b) Neo4j / DGraph (external graph DB)
- (c) BadgerDB / Pebble (embedded KV)
- (d) Native Go maps + adjacency lists

**Why not SQLite:**
- Recursive CTEs add SQL parsing overhead on every traversal (the hot path)
- FTS5 is redundant since InsaneSearch replaces text search with FHRR probes
- SQLite page cache adds memory we're trying to minimize
- Graph algorithms (BFS, Leiden, flow tracing) must pull data into Go structs anyway
- CGo dependency (go-sqlite3) adds build complexity and cross-compilation pain

**Why native Go (d):**
- Graph traversal is direct map/slice lookup -- O(1) per hop vs SQL round-trip
- Lower memory (no page cache, no SQL engine overhead)
- Zero CGo, pure Go -- trivial cross-compilation
- Natural fit with InsaneSearch and fragmind (all in-process Go data structures)
- Graph algorithms operate directly on the store without ETL
- Read-heavy, write-rare workload (build once, update incrementally) suits in-memory

**Persistence strategy:**
- `encoding/gob` serialization to disk on shutdown / after builds
- Atomic writes: serialize to temp file, then rename (crash-safe)
- Startup: deserialize from disk, fast (gob is efficient for Go types)
- Optional: periodic checkpoint during long watch sessions

**Concurrency model:**
- `sync.RWMutex` on the graph (readers don't block each other)
- Writes are serialized (single goroutine owns mutations)
- Probe/traversal is read-only (RLock)

**Risk:** No ad-hoc SQL queries for debugging. Mitigated by `gfg status` structured dumps and `gfg inspect` commands. Also: graph rebuilds from source are fast (<5s for 10K files), so the serialized file is a cache, not source of truth.

---

## D-04: MemPalace hierarchical organization

**Choice:** Adopt MemPalace's palace/wing/room hierarchy and AAAK compression for context management.

**Alternatives:**
- (a) Flat context (dump everything)
- (b) code-review-graph's community-based summaries
- (c) MemPalace layered loading (L0-L3)

**Rationale:**
- L0+L1 loads only ~170 tokens at startup vs code-review-graph's ~800 for minimal context
- AAAK compression is LLM-native (no decoding step, any model can read it)
- Wing/room mapping to communities/modules is natural
- Temporal knowledge graph prevents stale facts from corrupting LLM reasoning
- Progressive deepening (L0 -> L3) matches how developers explore code

**Risk:** AAAK format must be carefully designed per domain. For code, the format is more constrained than for general knowledge, which actually helps.

---

## D-05: fragmind-pigeon for multi-agent IPC

**Choice:** Use fragmind-pigeon's shared-memory rings and COI routing for multi-agent coordination.

**Alternatives:**
- (a) gRPC between agents
- (b) Redis pub/sub
- (c) fragmind-pigeon (SPSC rings + LOA + COI)

**Rationale:**
- ~167ns ring latency vs ~10us gRPC, ~100us Redis
- LOA zero-copy for hypervectors (128 KiB each at D=16384) -- no serialization
- COI concept-based routing maps naturally to code communities/files
- Already written in Go, heavily benchmarked, cross-platform
- QUIC gossip for cross-host scenarios without extra infrastructure

**Risk:** Adds operational complexity. Mitigated by making IPC optional -- single-agent mode works without pigeon.

---

## D-06: Dual-representation storage

**Choice:** Store every code entity in both the SQLite graph and the InsaneSearch semantic field.

**Alternatives:**
- (a) Graph only (deterministic, no fuzzy matching)
- (b) Semantic field only (associative, no structural traversal)
- (c) Both (dual representation)

**Rationale:**
- Graph excels at: impact radius, execution flows, dependency chains, exact lookups
- Semantic field excels at: partial-cue recall, "find something like X", fuzzy context
- Combined: "find auth-related functions" (field probe) then "what do they call?" (graph traversal)
- Cost is manageable: graph insert is O(1) map write, field insert is O(log n) HNSW

**Risk:** Keeping both in sync on updates. Mitigated by atomic update functions that write to both stores in a single operation.

---

## D-07: Pure Go per-language parsers (revised from tree-sitter)

**Choice:** Use stdlib `go/ast` for Go and lightweight regex+heuristic extractors for other languages. Zero CGo.

**Alternatives considered:**
- (a) tree-sitter via CGo (what code-review-graph uses)
- (b) tree-sitter via WASM (wazero runtime, pure Go, ~5-10x slower)
- (c) LSP integration (heavy, requires running language servers)
- (d) Per-language parsers: `go/ast` for Go, regex extractors for others

**Why not tree-sitter (a):**
- CGo adds build complexity, breaks easy cross-compilation
- We already dropped SQLite CGo -- adding it back for tree-sitter defeats the purpose
- We don't need full AST: just ~10 entity types per language (functions, classes, imports, calls)

**Why not WASM (b):**
- 5-10x slower than native for the same result
- Adds wazero dependency and WASM grammar blobs

**Why per-language (d):**
- Go: `go/ast` + `go/parser` from stdlib -- perfect, battle-tested, zero deps
- Python: regex for `def`, `class`, `import`, indentation-based scope
- TypeScript/JavaScript: regex for `function`, `class`, `import/export`, brace scope
- Java/C/Rust: similar structural regex extractors
- The subset we need (entity boundaries + call sites) is well-suited to pattern matching
- Fast, pure Go, trivial cross-compilation
- Each extractor is ~200-400 lines, easy to test and maintain

**Risk:** Regex extractors won't handle edge cases as well as full AST parsing. Mitigated by: (1) we only need structural extraction, not type inference; (2) Go is our primary target and `go/ast` is perfect; (3) other languages are best-effort and degrade gracefully.

---

## D-07b: Scratch-engram contextual memory layer

**Choice:** Add a scratch-engram layer that pre-materializes tree neighborhoods around hot code patterns for O(1) context retrieval.

**Alternatives:**
- (a) No engram, rely on graph BFS + InsaneSearch for all queries
- (b) Flat hash table of patterns (DeepSeek Engram style)
- (c) Scratch-engram with above/beside/below tree neighborhoods

**Why not flat hash (b):**
- Stores the pattern but not its context -- still need BFS to find callers/callees
- Misses the key insight: when you touch one entity, you almost always need its neighborhood

**Why scratch-engram (c):**
- Pre-assembles the tree neighborhood on first touch: above (callers, parent scope), beside (siblings in same scope), below (callees, contained entities)
- O(1) retrieval of entire context window -- no BFS, no probe
- Session-scoped working memory: builds up as developer works, discards/decays after
- Like CPU cache lines: don't cache one byte, cache the surrounding 64
- Dramatically reduces repeated BFS traversals during interactive sessions
- Complements InsaneSearch (fuzzy) and graph (structural) with exact pattern recall

**Inspired by:**
- DeepSeek Engram (O(1) hash-based conditional memory)
- Neuroscience engrams (memory traces with automatic neighborhood linking)
- CPU cache line prefetching (spatial locality)

---

## D-08: Temporal knowledge graph for fact validity

**Choice:** Track validity windows on graph edges (ValidFrom/ValidTo) to prevent stale facts.

**Alternatives:**
- (a) Replace edges on update (no history)
- (b) Git blame for temporal queries
- (c) Explicit validity windows per edge

**Rationale:**
- "What did X call last week?" is a real developer question
- Staleness detection prevents presenting outdated context to the LLM
- MemPalace demonstrated this pattern effectively
- Cheap to store (two int64 fields per edge)

**Risk:** History accumulation. Mitigated by compaction: edges older than configurable threshold get archived.

---

## D-09: MCP stdio transport

**Choice:** Expose tools via MCP over stdio, matching code-review-graph's approach.

**Alternatives:**
- (a) HTTP REST API
- (b) gRPC
- (c) MCP stdio

**Rationale:**
- Direct integration with Claude Code, Cursor, Windsurf, Zed, etc.
- No port conflicts or firewall issues
- code-review-graph validated the tool set (22+ tools)
- FastMCP / mcp-go libraries handle protocol details

**Risk:** stdio is single-client. For multi-agent, each agent gets its own MCP server process sharing the same graph via pigeon IPC.

---

## D-10: Incremental-first update strategy

**Choice:** Default to incremental updates with hash-based file change detection, same as code-review-graph.

**Alternatives:**
- (a) Full rebuild on every change
- (b) File watcher + debounce (300ms)
- (c) Hash-based incremental with dependent discovery

**Rationale:**
- SHA256 file hash comparison is O(1) per file
- Dependent discovery (2-hop) catches transitive invalidation
- 500-file expansion limit prevents runaway cascades
- Watch mode with 300ms debounce for IDE integration
- Typically <1 second for single-file changes

**Risk:** Over-aggressive hash caching could miss changes. Mitigated by periodic full-rebuild option.

---

## D-11: Decay-driven context freshness

**Choice:** Use InsaneSearch's exponential decay to naturally age code context.

**Alternatives:**
- (a) Manual invalidation
- (b) LRU cache
- (c) Exponential decay with reinforcement

**Rationale:**
- Recently committed files are more relevant -- decay reflects this automatically
- Reinforcement on git events (commit, checkout) keeps active code vivid
- Salience floor preserves core APIs even when untouched
- No manual cache management needed

**Risk:** Decay rate tuning. Default half-life of ~693s works for interactive sessions; configurable for batch operations.

---

## D-12: Module path vs remote URL

**Choice:** Go module path `github.com/vinq1911/go-figure-graph`, remote at `github_vinq/vinq1911/go-figure-graph`.

**Rationale:** Go import paths must be valid domain paths. The actual git remote may differ. `go.mod` declares the canonical import path.

---

## D-13: Receiver-type tracking is mandatory for Go method resolution

**Choice:** Track variable-to-type mappings during function body parsing to resolve `receiver.Method()` calls to their qualified node names.

**Discovered:** E2E testing. Without this, 86% of Go call edges fail to resolve because `g.AddNode()` produces target `g.AddNode` but the node is stored as `graph.*Graph.AddNode`.

**Implementation:** Three sources of var->type bindings:
1. Method receiver from function signature (`func (g *Graph)` -> `g` is `*Graph`)
2. Parameter types from function signature
3. Local `:=` assignments with composite literals or `&Type{}`

**Impact:** CALLS edges resolved jumped from 138 to 165 (+20%). ImpactRadius(AddNode) went from 0 to 8 nodes.

**Lesson:** For Go, method call resolution is more important than any other parser feature. A parser that can't do this produces a disconnected graph.

---

## D-14: Two-pass parsing for cross-file resolution

**Choice:** Production parser should use two passes: (1) collect all type/method declarations across all files, (2) resolve calls with the full type registry.

**Discovered:** E2E testing. Single-file parsing can resolve intra-file method calls (same receiver type) but cannot resolve calls where the variable type was defined in another file or passed as a parameter from another package.

**Current gap:** ~885 unresolved edges, of which ~200 are cross-file intra-repo calls (the rest are external stdlib, correctly unresolved).

**code-review-graph precedent:** The Python implementation uses a similar two-pass approach: pre-scan for scope collection, then recursive node/edge extraction with the full scope cache.

---

## D-15: CONTAINS edges are structurally essential

**Choice:** Emit CONTAINS edges from file nodes to top-level declarations and from type nodes to their methods.

**Discovered:** E2E testing. Without CONTAINS edges, the engram's Above neighborhood was always empty for functions that aren't called by other functions in the same file. The "parent" relation in the tree neighborhood requires explicit containment edges.

**Implementation:** 117 CONTAINS edges added (file->toplevel, type->method). The engram now correctly detects backward CONTAINS edges as "parent" rather than "called_by".

**Impact:** Engram neighborhoods become structurally complete -- every node has a vertical context (who contains it, what it contains).

---

## D-16: Unresolved external edges are a feature

**Choice:** Do not create placeholder nodes for unresolved call targets (e.g., `fmt.Println`, `sort.Slice`).

**Discovered:** E2E testing. 885 unresolved edges to stdlib functions correctly represent the boundary of our graph. Creating placeholder nodes would bloat the graph with thousands of external entities that we can't meaningfully analyze.

**Alternative considered:** Create "external" nodes with a special kind. Rejected because: (1) it inflates node count 3-4x, (2) these nodes have no structural information (no file, no line, no params), (3) they pollute search results and engram neighborhoods.

**Future option:** Optional external-reference tracking as a separate index, not in the main graph.
