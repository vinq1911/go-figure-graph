// Package graph provides the native Go in-memory code knowledge graph store.
//
// It stores code entities (nodes) and their relationships (edges) extracted
// from source code via tree-sitter parsing, using adjacency-list indexes for
// O(1) lookups and direct BFS traversal. Persists to disk via gob serialization
// with atomic writes (temp file + rename). Pure Go, zero CGo, zero SQL.
package graph
