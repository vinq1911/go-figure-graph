# Roadmap

## Phase 0: Foundation (current)

- [x] Project documentation (README, architecture, decisions)
- [ ] Go module initialization
- [ ] Directory skeleton with package stubs
- [ ] CI setup (go vet, go test, golangci-lint)

## Phase 1: Graph Store

Native Go in-memory graph with adjacency-list indexes and gob persistence.

- [ ] Types: Node, Edge, NodeKind, EdgeKind with weights
- [ ] Graph struct: maps for nodes, byName, byFile, byKind, forward/backward adjacency
- [ ] Node/Edge CRUD (AddNode, AddEdge, RemoveNode, RemoveEdge)
- [ ] File-level atomic replace (ReplaceFile: remove old nodes/edges, insert new)
- [ ] Lookup: ByID, ByName, ByFile, ByKind
- [ ] Impact radius: BFS on forward+backward adjacency lists, depth-limited
- [ ] Keyword search: substring match on node names/qualified names
- [ ] Gob persistence: Save (atomic temp+rename), Load
- [ ] Concurrency: RWMutex (readers don't block, writes serialized)
- [ ] Unit tests (CRUD, BFS traversal, persistence round-trip, concurrency)

**Exit criteria:** Can store nodes/edges, BFS impact radius, persist/reload, pass all tests.

## Phase 2: Parser

Multi-language AST extraction via tree-sitter.

- [ ] CGo tree-sitter bindings (or go-tree-sitter library evaluation)
- [ ] Language detection (extension-to-lang map)
- [ ] Core language support: Go, Python, TypeScript/JavaScript, Java, Rust, C/C++
- [ ] Node extraction (functions, classes, types, constants, interfaces)
- [ ] Edge extraction (calls, imports, inherits, implements, contains)
- [ ] Scope resolution (qualified names from parent context + imports)
- [ ] Test detection (naming patterns, annotations)
- [ ] Extended language support: Ruby, Kotlin, Swift, PHP, Scala
- [ ] Special format handling: Vue SFC, Jupyter notebooks
- [ ] Unit tests per language

**Exit criteria:** Can parse a multi-language repo and produce correct nodes/edges.

## Phase 3: Semantic Field Integration

Wire InsaneSearch as the associative memory layer.

- [ ] Import or embed InsaneSearch core (ComplexVec, Bind, Unbind, Superpose, HNSW)
- [ ] Symbol registry for code roles (file, kind, name, parent, language, etc.)
- [ ] Encoding pipeline: graph node -> FHRR hypervector
- [ ] Dual-write: atomic graph + field insert
- [ ] Probe API: partial cue, noisy cue, relational query
- [ ] Decay integration: git events -> reinforce, background decay goroutine
- [ ] Hybrid search: FTS5 + FHRR probe with RRF merge
- [ ] Benchmarks (recall, latency at production D=16384)

**Exit criteria:** Can encode all graph nodes as hypervectors, probe with partial cues, achieve >90% top-1 recall.

## Phase 4: CLI + Build Pipeline

End-to-end build, update, and watch.

- [ ] `gfg build` -- full graph + field construction from source tree
- [ ] `gfg update` -- incremental (hash-based + dependent discovery)
- [ ] `gfg watch` -- file system watcher with 300ms debounce
- [ ] `gfg status` -- statistics (nodes, edges, communities, field size)
- [ ] `.go-figure-graphignore` support (glob patterns)
- [ ] Progress reporting (files parsed, nodes stored)
- [ ] Parallel parsing (worker pool) with serial graph/field writes

**Exit criteria:** Can build a graph from a real repo, incrementally update on file changes.

## Phase 5: Analysis

Execution flows, communities, risk scoring, change detection.

- [ ] Execution flow tracing (BFS from entry points, max depth 15)
- [ ] Flow criticality scoring (file spread, security keywords, test coverage gaps)
- [ ] Community detection (Leiden algorithm via igraph-go or pure Go implementation)
- [ ] Community naming (prefix + dominant class + keyword extraction)
- [ ] Cohesion scoring (internal density vs external edges)
- [ ] Git change detection (diff line ranges -> node mapping)
- [ ] Risk scoring (multi-factor: flows, callers, security, tests)
- [ ] Dead code detection (no incoming edges, excluding framework patterns)
- [ ] Refactoring suggestions (rename preview, move recommendations)

**Exit criteria:** Can trace flows, detect communities, score risks for a real repo.

## Phase 6: Palace Layer

MemPalace organization and AAAK compression.

- [ ] Palace hierarchy: wings (auto from communities), rooms (file clusters)
- [ ] Halls: shared facts (tech stack, conventions, entry points)
- [ ] AAAK compression engine (node/edge summaries -> abbreviated format)
- [ ] L0 generation (repo identity, ~50 tokens)
- [ ] L1 generation (wing summaries, ~120 tokens)
- [ ] L2 generation (room-level context, on-demand)
- [ ] L3 pass-through (full node details)
- [ ] Temporal knowledge graph (validity windows on edges)
- [ ] Staleness detection (flag edges past validity window)

**Exit criteria:** L0+L1 loads in <170 tokens, L2 provides relevant context on topic match.

## Phase 7: MCP Server

Expose everything via Model Context Protocol.

- [ ] mcp-go library integration (stdio transport)
- [ ] Core tools: build_graph, update_graph, get_graph_status
- [ ] Context tools: get_minimal_context (L0+L1), get_detailed_context (L2+L3)
- [ ] Search tools: search_nodes (FTS5), semantic_search (FHRR probe)
- [ ] Analysis tools: get_impact_radius, detect_changed_files, analyze_changes
- [ ] Flow tools: get_execution_flows, get_affected_flows
- [ ] Architecture tools: get_communities, get_architecture_overview
- [ ] Refactor tools: preview_rename, find_dead_code, suggest_refactorings
- [ ] Session state tracking (tool call history for intent inference)
- [ ] Hint system (next-step suggestions based on recent tools)
- [ ] Platform auto-install (Claude Code, Cursor, Windsurf, Zed)

**Exit criteria:** All 22+ MCP tools functional, tested with Claude Code.

## Phase 8: IPC Layer (fragmind-pigeon)

Multi-agent coordination.

- [ ] Import fragmind-pigeon as dependency
- [ ] COI concept encoding for code entities (repo/community/file/node)
- [ ] Graph update publication (pigeon ring -> other agents)
- [ ] Semantic field sync (LOA for hypervector transfer)
- [ ] Multi-agent session protocol (who owns the write lock)
- [ ] Cross-host QUIC gossip for distributed teams
- [ ] Graceful degradation (single-agent mode without pigeon)

**Exit criteria:** Two Claude instances share graph updates in real-time via pigeon.

## Phase 9: Visualization + Documentation

- [ ] D3.js HTML graph export (ported from code-review-graph)
- [ ] Community aggregation view
- [ ] Wiki generation from communities
- [ ] Interactive graph server (optional local HTTP)

## Future

- **Encoder plugins** -- text, audio, image modality encoders for InsaneSearch
- **Cross-repo search** -- registry + field federation across multiple repos
- **Event log** -- append-only durable store for InsaneSearch thoughts (replay/audit)
- **Namespace sharding** -- parallel writes across namespaces for high-throughput
- **RDMA transport** -- fragmind roadmap item for datacenter-scale IPC
