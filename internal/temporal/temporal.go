// Package temporal provides a temporal knowledge graph that tracks
// fact validity windows on graph edges.
//
// It records when relationships were established and invalidated,
// enabling historical queries ("what did X call last week?") and
// staleness detection to prevent stale context in LLM responses.
package temporal
