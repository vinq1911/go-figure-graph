# E2E Test Report

**Date:** 2026-04-13
**Platform:** macOS ARM64 (Apple Silicon)
**Go:** 1.23
**Repo:** go-figure-graph (self-test / dogfood)

## Test Matrix

| # | Test | What it proves | Result |
|---|------|---------------|--------|
| 01 | ParseSelfIntoGraph | go/ast parser extracts real code structure | PASS |
| 02 | ImpactRadius | BFS blast radius works on real graph | PASS |
| 03 | BFS | Forward traversal reaches connected nodes | PASS |
| 04 | KeywordSearch | Search ranks correct results at #1 | PASS |
| 05 | PersistenceRoundtrip | Save/load preserves all nodes, edges, counts | PASS |
| 06 | EngramOnRealGraph | Engram assembles real neighborhoods via adapter | PASS |
| 07 | EngramSession | Multi-touch reinforcement + scratch notes | PASS |
| 08 | ConcurrentStress | 50 goroutines, no data races | PASS |
| 09 | PerformanceBenchmarks | Latency meets targets | PASS |
| 10 | FullPipelineRoundtrip | parse -> graph -> save -> load -> engram -> verify | PASS |
| 11 | GraphInventory | Structural dump for manual inspection | PASS |

**Total: 47 tests across 3 packages (21 graph + 15 engram + 11 E2E). All passing.**

## Parse Results (dogfood: this repo)

| Metric | Value |
|--------|-------|
| Files parsed | 21 |
| Parse errors | 0 |
| Nodes created | 232 |
| Edges resolved | 138 |
| Edges unresolved | 835 |
| Functions | 75 |
| Structs/Types | 24 |
| Test functions | 47 |
| Interfaces | 1 |
| Constants | 19 |
| Imports (modules) | 17 |

## Performance Benchmarks

| Operation | Latency | Notes |
|-----------|---------|-------|
| **Engram Probe (cached)** | **50 ns** | O(1) hash lookup confirmed |
| **ImpactRadius (depth=3)** | **60 ns** | BFS on adjacency lists |
| **Engram Touch (cold)** | **1.6 us** | Includes neighborhood assembly |
| **KeywordSearch** | **21 us** | Substring scan over 232 nodes |
| **Graph Load** | **138 us** | Deserialize 20.9 KB gob |
| **Graph Save** | **313 us** | Atomic temp+rename |
| **Full repo parse** | **3.0 ms** | 21 Go files via go/ast |
| **Concurrent throughput** | **449K ops/sec** | 50 goroutines, mixed operations |

### Memory

| Metric | Value |
|--------|-------|
| Heap allocation | 2.0 MB |
| Serialized graph | 20.9 KB |

### vs Python code-review-graph targets

| Dimension | Python target | Go actual | Improvement |
|-----------|--------------|-----------|-------------|
| Memory | 100-500 MB | 2.0 MB | **50-250x** |
| Engram probe | N/A (no engram) | 50 ns | New capability |
| Graph save | ~100ms (SQLite) | 313 us | **~300x** |
| Graph load | ~200ms (SQLite) | 138 us | **~1400x** |

## E2E Coverage Map

```
Source files on disk
    |
    v
[E2E-01] go/ast parser -----> 21 files, 232 nodes, 0 errors
    |
    v
[E2E-11] Graph inventory ----> node kinds, edge kinds, per-file counts
    |
    v
[E2E-02] ImpactRadius ------> bidirectional BFS, depth-ordered
[E2E-03] BFS ----------------> forward traversal, seed+reachable
[E2E-04] KeywordSearch ------> rank-1 hits for key patterns
    |
    v
[E2E-05] Persistence -------> save 20.9KB, reload, counts match
    |
    v
[E2E-06] Engram + adapter --> Touch resolves, neighborhoods assembled
[E2E-07] Session simulation -> reinforcement, scratch notes, ordering
    |
    v
[E2E-08] Concurrent stress --> 50 goroutines, no races, 449K ops/sec
[E2E-09] Perf benchmarks ----> full latency report
    |
    v
[E2E-10] Full roundtrip -----> parse -> graph -> save -> load -> engram
                                neighborhoods survive serialization
```

## Known Gaps

### 1. Method call resolution (HIGH)

The go/ast parser extracts call targets as `pkg.Func` but methods are stored as `pkg.*Recv.Method`. This causes 835 unresolved edges out of 973 total call references. The parser needs receiver-aware name resolution.

**Impact:** Engram Above/Below neighborhoods are sparse for method-heavy code. Beside (sibling) detection works correctly since it uses file-path matching.

**Fix:** In the production parser (Phase 2), resolve `self.Method()` calls by tracking receiver types and matching to `*Type.Method` qualified names.

### 2. Cross-package edge resolution

Calls to functions in other packages (e.g., `fmt.Println`) are resolved as `fmt.Println` but no node exists for stdlib functions. This is expected -- we only graph the repo's own code.

**Impact:** None for structural analysis. The 835 unresolved edges include both method-name mismatches (fixable) and external stdlib calls (by design).

### 3. No CONTAINS edges

The current parser doesn't emit CONTAINS edges (struct -> method, package -> function). This means the "parent" relation in engram neighborhoods is never populated.

**Fix:** Emit CONTAINS edges from type declarations to their methods, and from file nodes to top-level declarations.

### 4. No IMPORTS_FROM edges

Import relationships are parsed as nodes but not connected to the importing file with edges.

**Fix:** Emit IMPORTS_FROM edges from file nodes to import module nodes.

## Architectural Validation

The E2E tests validate three key architectural decisions:

**D-03 (Native Go graph over SQLite):** Graph load in 138us vs estimated 200ms for SQLite. Impact radius query in 60ns. The native adjacency-list approach is orders of magnitude faster.

**D-07b (Scratch-engram):** Probe at 50ns confirms O(1). The engram correctly assembles sibling neighborhoods even on a real codebase. Session reinforcement and scratch notes work as designed.

**D-06 (Dual representation):** The GraphAdapter successfully bridges pkg/graph to the engram's GraphView interface, confirming the separation works and the engram is truly graph-agnostic.

## Conclusion

The core pipeline (parse -> graph -> engram) works end-to-end on real code. Performance exceeds targets by 50-1400x vs Python estimates. The main gap is call resolution quality, which is a Phase 2 (parser) concern, not a graph or engram issue. The architecture is validated.
