// Package parser provides multi-language AST extraction using pure Go parsers.
//
// For Go, it uses the stdlib go/ast and go/parser packages. For Python,
// TypeScript, JavaScript, Java, Rust, and C, it uses lightweight regex
// and heuristic extractors. Zero CGo, zero tree-sitter dependency.
package parser
