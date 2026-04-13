package engram

// This file provides a ready-made adapter for go-figure-graph's pkg/graph.
// If you're using scratch-engram as a standalone library with a different
// graph, implement GraphView directly and ignore this file.

import "github.com/vinq1911/go-figure-graph/pkg/graph"

// GraphAdapter wraps a *graph.Graph to implement [GraphView].
type GraphAdapter struct {
	G *graph.Graph
}

// Ensure GraphAdapter implements GraphView at compile time.
var _ GraphView = (*GraphAdapter)(nil)

func (a *GraphAdapter) NodeByName(qualifiedName string) *NodeInfo {
	n := a.G.NodeByName(qualifiedName)
	if n == nil {
		return nil
	}
	return nodeToInfo(n)
}

func (a *GraphAdapter) Node(id uint32) *NodeInfo {
	n := a.G.Node(id)
	if n == nil {
		return nil
	}
	return nodeToInfo(n)
}

func (a *GraphAdapter) NodesByFile(filePath string) []uint32 {
	return a.G.NodesByFile(filePath)
}

func (a *GraphAdapter) ForwardEdges(id uint32) []EdgeInfo {
	edges := a.G.ForwardEdges(id)
	out := make([]EdgeInfo, len(edges))
	for i, e := range edges {
		out[i] = EdgeInfo{Source: e.Source, Target: e.Target, Kind: e.Kind.String()}
	}
	return out
}

func (a *GraphAdapter) BackwardEdges(id uint32) []EdgeInfo {
	edges := a.G.BackwardEdges(id)
	out := make([]EdgeInfo, len(edges))
	for i, e := range edges {
		out[i] = EdgeInfo{Source: e.Source, Target: e.Target, Kind: e.Kind.String()}
	}
	return out
}

func (a *GraphAdapter) Search(query string, maxResults int) []SearchHit {
	results := a.G.KeywordSearch(query, maxResults)
	out := make([]SearchHit, len(results))
	for i, r := range results {
		out[i] = SearchHit{NodeID: r.NodeID, Score: r.Score}
	}
	return out
}

func nodeToInfo(n *graph.Node) *NodeInfo {
	return &NodeInfo{
		ID:            n.ID,
		QualifiedName: n.QualifiedName,
		Kind:          n.Kind.String(),
		FilePath:      n.FilePath,
		ParentName:    n.ParentName,
	}
}
