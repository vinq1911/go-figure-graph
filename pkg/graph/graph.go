// Package graph provides the SQLite-backed code knowledge graph store.
//
// It stores code entities (nodes) and their relationships (edges) extracted
// from source code via tree-sitter parsing. Supports impact radius queries
// via recursive CTEs, full-text search via FTS5, and incremental updates
// via file-hash-based change detection.
package graph
