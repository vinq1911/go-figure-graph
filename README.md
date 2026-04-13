# go-figure-graph

A hyperspeed distributed memory substrate for AI coding assistants. Reimplements [code-review-graph](https://github.com/tirth8205/code-review-graph) in Go, augmented with associative semantic memory ([InsaneSearch](https://github.com/fragmind)), zero-copy IPC ([fragmind-pigeon](https://github.com/fragmind)), and hierarchical memory organization ([MemPalace](https://recca0120.github.io/en/2026/04/08/mempalace-ai-memory-system/)).

## Why

AI coding assistants re-read entire codebases for every task. code-review-graph demonstrated 8.2x token reduction by building a structural knowledge graph. go-figure-graph takes this further:

- **Go instead of Python** -- 10-50 MB vs 100-500 MB memory, native concurrency, no interpreter overhead
- **FHRR hypervectors instead of neural embeddings** -- no ML model loading, algebraic composition, partial-cue retrieval, reversible binding
- **Shared-memory IPC** -- multi-agent coordination at ~167ns latency via fragmind rings
- **MemPalace organization** -- hierarchical compression (L0-L3 loading), ~170 tokens at startup vs thousands

## Architecture

```
Query arrives
    |
    v  O(1)
Scratch-Engram -----> hit? return pre-assembled tree neighborhood
    |                 (above/beside/below in one bucket)
    v  O(log n)
Semantic Field -----> fuzzy match via FHRR partial-cue probe
    |
    v  O(1)/hop
Graph Store --------> BFS on adjacency lists for structure
```

Full system:

```
+-----------------------------------------------------------+
|  go-figure-graph                                          |
|                                                           |
|  Palace Layer          Graph Layer        Temporal Layer   |
|  Wings/Rooms/Halls     Adjacency lists    Fact validity    |
|  AAAK compression      Pure Go maps       Staleness detect |
|  L0-L3 loading         BFS traversal                      |
|       |                       |                  |        |
|       +-----------+-----------+------------------+        |
|                   |                                        |
|  Scratch-Engram (session-scoped, O(1))                    |
|  Hash buckets with above/beside/below neighborhoods       |
|       |                                                    |
|  Semantic Field (InsaneSearch)                             |
|  FHRR ComplexVec D=16384, HNSW probe, decay/reinforce     |
|       |                                                    |
|  Pigeon IPC (fragmind, optional)                          |
|  SPSC rings, LOA zero-copy, QUIC gossip                   |
+-----------------------------------------------------------+
```

## Triple-Representation Model

Every code entity gets three representations:

1. **Graph node** in native adjacency lists -- explicit edges (CALLS, IMPORTS, INHERITS) for deterministic traversal
2. **Hypervector** in the semantic field -- for associative retrieval via partial cues
3. **Engram bucket** (on touch) -- pre-assembled tree neighborhood for O(1) context recall

```go
// A function's semantic core encodes its structural identity
semanticCore = superpose([
    bind(roleFile, fileVec),
    bind(roleKind, kindVec),     // Function, Class, etc.
    bind(roleName, nameVec),
    bind(roleParent, parentVec),
    bind(roleLang, langVec),
], weights)
```

Probe with a partial cue ("a Python function related to auth") and get back the right nodes without exact keywords.

## Layered Loading (from MemPalace)

| Layer | Content | Tokens | When |
|-------|---------|--------|------|
| L0 | Repo identity, tech stack, entry points | ~50 | Always |
| L1 | Community summaries (AAAK compressed) | ~120 | Always |
| L2 | Relevant file cluster + edges | 200-500 | On topic match |
| L3 | Full node details + source | Variable | On explicit request |

## Key Advantages Over Python code-review-graph

| Dimension | Python | Go |
|-----------|--------|-----|
| Memory | 100-500 MB | 10-50 MB |
| Graph | SQLite + CTE queries | Native adjacency lists (zero SQL overhead) |
| Parse | tree-sitter via Python bindings | tree-sitter via CGo |
| Search | sentence-transformers (384-dim) | FHRR hypervectors (16384-dim, no ML) |
| IPC | N/A (single process) | shared-memory rings (~167ns) |
| Concurrency | asyncio.to_thread() | goroutines + lock-free rings |
| CGo deps | go-sqlite3, tree-sitter | **none** (pure Go) |
| Parser | tree-sitter via Python bindings | go/ast + regex extractors |

## Project Structure

```
go-figure-graph/
  cmd/
    gfg/              CLI (build, update, watch, serve)
    gfg-mcp/          MCP server (stdio)
  pkg/
    graph/             Native Go graph store (adjacency lists)
    engram/            Scratch-engram (O(1) tree neighborhoods)
    parser/            Pure Go per-language extractors
    field/             InsaneSearch semantic field
    palace/            MemPalace organization
    ipc/               fragmind pigeon integration
    mcp/               MCP tool definitions
    flows/             Execution flow analysis
    communities/       Leiden clustering
    changes/           Git change detection + risk scoring
  internal/
    lang/              Per-language parsers (go/ast, regex)
    temporal/          Temporal knowledge graph
```

## MCP Tools

Exposed via stdio MCP server for Claude Code, Cursor, Windsurf, Zed, and others:

- `build_graph` / `update_graph` -- full or incremental graph construction
- `get_minimal_context` / `get_detailed_context` -- layered token-efficient context
- `search_nodes` / `semantic_search` -- keyword + hypervector search
- `get_impact_radius` -- blast radius analysis (SQL CTE + FHRR probe)
- `detect_changed_files` / `analyze_changes` -- git diff to risk scoring
- `get_execution_flows` / `get_affected_flows` -- entry point tracing
- `get_communities` / `get_architecture_overview` -- structural clustering
- `preview_rename` / `find_dead_code` / `suggest_refactorings` -- code transformation

## Building

```bash
go build ./cmd/gfg
go build ./cmd/gfg-mcp
```

## Status

Early development. See [docs/roadmap.md](docs/roadmap.md) for the implementation plan.

## License

MIT
