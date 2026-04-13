// Package changes provides git-based change detection and risk scoring.
//
// It maps git diff line ranges to graph nodes, computes multi-factor
// risk scores (flow participation, cross-community callers, test coverage,
// security keywords), and identifies affected execution flows.
package changes
