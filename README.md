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
Claude / MCP Clients
        |  MCP (stdio)
        v
+--------------------------------------------------+
|  go-figure-graph                                  |
|                                                   |
|  Palace Layer          Graph Layer                |
|  (MemPalace)           (code-review-graph)        |
|  Wings/Rooms/Halls     Adjacency lists            |
|  AAAK compression      tree-sitter AST            |
|  L0-L3 loading         Impact radius / flows      |
|       |                       |                   |
|       +----------+------------+                   |
|                  |                                 |
|  Semantic Field (InsaneSearch)                     |
|  FHRR ComplexVec D=16384                           |
|  Bind/Unbind/Superpose                             |
|  HNSW probe, decay, reinforce                      |
|       |                                            |
|  Pigeon IPC (fragmind)                             |
|  SPSC rings, LOA zero-copy                         |
|  COI routing, QUIC gossip                          |
+--------------------------------------------------+
```

## Dual-Representation Model

Every code entity gets two representations:

1. **Graph node** in native adjacency lists -- explicit edges (CALLS, IMPORTS, INHERITS) for deterministic traversal
2. **Hypervector** in the semantic field -- for associative retrieval via partial cues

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
| CGo deps | go-sqlite3 | tree-sitter only |

## Project Structure

```
go-figure-graph/
  cmd/
    gfg/              CLI (build, update, watch, serve)
    gfg-mcp/          MCP server (stdio)
  pkg/
    graph/             Native Go graph store
    parser/            tree-sitter AST extraction
    field/             InsaneSearch semantic field
    palace/            MemPalace organization
    ipc/               fragmind pigeon integration
    mcp/               MCP tool definitions
    flows/             Execution flow analysis
    communities/       Leiden clustering
    changes/           Git change detection + risk scoring
  internal/
    treesitter/        Language-specific parsers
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
