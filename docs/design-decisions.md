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
- Cost is manageable: graph insert is O(1) SQLite write, field insert is O(log n) HNSW

**Risk:** Keeping both in sync on updates. Mitigated by atomic update functions that write to both stores in a single operation.

---

## D-07: tree-sitter for multi-language parsing

**Choice:** Use tree-sitter via CGo bindings for AST extraction, same as code-review-graph.

**Alternatives:**
- (a) Language-specific parsers (go/ast, babel, etc.)
- (b) LSP integration
- (c) tree-sitter

**Rationale:**
- Single parser engine for 19+ languages
- Robust error recovery (handles malformed/partial code)
- Consistent AST structure across languages
- Fast incremental parsing (re-parse only changed regions)
- code-review-graph validated the approach and identified the right AST queries

**Risk:** CGo adds build complexity (needs C compiler). Acceptable tradeoff for parser quality.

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
