// Package flows provides execution flow analysis.
//
// It traces paths from entry points (main functions, HTTP handlers, test
// functions) via BFS, computes criticality scores based on file spread,
// security keywords, test coverage gaps, and external call count.
package flows
