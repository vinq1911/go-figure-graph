// Package lang provides pure Go per-language code extractors.
//
// Each language has a lightweight extractor that identifies structural
// entities (functions, classes, types, imports) and relationships (calls,
// imports, inheritance) using go/ast for Go and regex+heuristics for others.
// Zero CGo, zero tree-sitter dependency.
package lang
