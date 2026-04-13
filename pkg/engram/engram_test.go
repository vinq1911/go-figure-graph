package engram

import (
	"sync"
	"testing"
)

// ---------- In-memory graph for testing (implements GraphView) ----------

type testNode struct {
	id         uint32
	name       string
	kind       string
	filePath   string
	parentName string
}

type testEdge struct {
	source uint32
	target uint32
	kind   string
}

type testGraph struct {
	nodes    map[uint32]*testNode
	byName   map[string]*testNode
	byFile   map[string][]uint32
	forward  map[uint32][]testEdge
	backward map[uint32][]testEdge
}

func newTestGraph() *testGraph {
	return &testGraph{
		nodes:    make(map[uint32]*testNode),
		byName:   make(map[string]*testNode),
		byFile:   make(map[string][]uint32),
		forward:  make(map[uint32][]testEdge),
		backward: make(map[uint32][]testEdge),
	}
}

func (g *testGraph) add(id uint32, name, kind, file, parent string) {
	n := &testNode{id: id, name: name, kind: kind, filePath: file, parentName: parent}
	g.nodes[id] = n
	g.byName[name] = n
	g.byFile[file] = append(g.byFile[file], id)
}

func (g *testGraph) edge(src, tgt uint32, kind string) {
	e := testEdge{source: src, target: tgt, kind: kind}
	g.forward[src] = append(g.forward[src], e)
	g.backward[tgt] = append(g.backward[tgt], e)
}

func (g *testGraph) NodeByName(qualifiedName string) *NodeInfo {
	n, ok := g.byName[qualifiedName]
	if !ok {
		return nil
	}
	return &NodeInfo{ID: n.id, QualifiedName: n.name, Kind: n.kind, FilePath: n.filePath, ParentName: n.parentName}
}

func (g *testGraph) Node(id uint32) *NodeInfo {
	n, ok := g.nodes[id]
	if !ok {
		return nil
	}
	return &NodeInfo{ID: n.id, QualifiedName: n.name, Kind: n.kind, FilePath: n.filePath, ParentName: n.parentName}
}

func (g *testGraph) NodesByFile(filePath string) []uint32 {
	ids := g.byFile[filePath]
	out := make([]uint32, len(ids))
	copy(out, ids)
	return out
}

func (g *testGraph) ForwardEdges(id uint32) []EdgeInfo {
	var out []EdgeInfo
	for _, e := range g.forward[id] {
		out = append(out, EdgeInfo{Source: e.source, Target: e.target, Kind: e.kind})
	}
	return out
}

func (g *testGraph) BackwardEdges(id uint32) []EdgeInfo {
	var out []EdgeInfo
	for _, e := range g.backward[id] {
		out = append(out, EdgeInfo{Source: e.source, Target: e.target, Kind: e.kind})
	}
	return out
}

func (g *testGraph) Search(query string, maxResults int) []SearchHit {
	// Simple substring match
	var hits []SearchHit
	for _, n := range g.nodes {
		if contains(n.name, query) {
			hits = append(hits, SearchHit{NodeID: n.id, Score: 1.0})
			if len(hits) >= maxResults {
				break
			}
		}
	}
	return hits
}

// ---------- Test fixtures ----------

func makeTestGraph() *testGraph {
	g := newTestGraph()

	g.add(1, "handler.HandleLogin", "Function", "handler.go", "handler")
	g.add(2, "auth.Validate", "Function", "auth.go", "auth")
	g.add(3, "auth.Refresh", "Function", "auth.go", "auth")
	g.add(4, "auth.Logout", "Function", "auth.go", "auth")
	g.add(5, "db.FindUser", "Function", "db.go", "db")
	g.add(6, "db.CheckPassword", "Function", "db.go", "db")
	g.add(7, "jwt.Parse", "Function", "jwt.go", "jwt")

	g.edge(1, 2, "CALLS") // HandleLogin -> Validate
	g.edge(1, 3, "CALLS") // HandleLogin -> Refresh
	g.edge(2, 5, "CALLS") // Validate -> FindUser
	g.edge(2, 6, "CALLS") // Validate -> CheckPassword
	g.edge(2, 7, "CALLS") // Validate -> jwt.Parse

	return g
}

// ---------- Tests ----------

func TestTouchAndProbe(t *testing.T) {
	g := makeTestGraph()
	se := New(g, DefaultConfig())

	b := se.Touch("auth.Validate")
	if b == nil {
		t.Fatal("Touch returned nil")
	}
	if b.NodeID != 2 {
		t.Fatalf("wrong node ID: %d", b.NodeID)
	}
	if b.HitCount != 1 {
		t.Fatalf("expected hit count 1, got %d", b.HitCount)
	}

	b2 := se.Probe("auth.Validate")
	if b2 == nil {
		t.Fatal("Probe returned nil")
	}
	if b2.HitCount != 2 {
		t.Fatalf("expected hit count 2, got %d", b2.HitCount)
	}
}

func TestProbeMiss(t *testing.T) {
	g := makeTestGraph()
	se := New(g, DefaultConfig())

	if se.Probe("nonexistent") != nil {
		t.Fatal("expected nil for miss")
	}
}

func TestTouchNonexistent(t *testing.T) {
	g := makeTestGraph()
	se := New(g, DefaultConfig())

	if se.Touch("totally.fake.thing") != nil {
		t.Fatal("expected nil for nonexistent pattern")
	}
}

func TestAboveNeighborhood(t *testing.T) {
	g := makeTestGraph()
	se := New(g, DefaultConfig())

	b := se.Touch("auth.Validate")
	if b == nil {
		t.Fatal("Touch returned nil")
	}

	found := false
	for _, n := range b.Above {
		if n.QualifiedName == "handler.HandleLogin" {
			found = true
			if n.Relation != "called_by" {
				t.Fatalf("expected 'called_by', got %q", n.Relation)
			}
			if n.Depth != 1 {
				t.Fatalf("expected depth 1, got %d", n.Depth)
			}
		}
	}
	if !found {
		t.Fatalf("HandleLogin not in Above. Got: %v", b.Above)
	}
}

func TestBelowNeighborhood(t *testing.T) {
	g := makeTestGraph()
	se := New(g, DefaultConfig())

	b := se.Touch("auth.Validate")
	if b == nil {
		t.Fatal("Touch returned nil")
	}

	names := make(map[string]bool)
	for _, n := range b.Below {
		names[n.QualifiedName] = true
	}

	for _, name := range []string{"db.FindUser", "db.CheckPassword", "jwt.Parse"} {
		if !names[name] {
			t.Fatalf("%s not in Below. Got: %v", name, b.Below)
		}
	}
}

func TestBesideNeighborhood(t *testing.T) {
	g := makeTestGraph()
	se := New(g, DefaultConfig())

	b := se.Touch("auth.Validate")
	if b == nil {
		t.Fatal("Touch returned nil")
	}

	names := make(map[string]bool)
	for _, n := range b.Beside {
		names[n.QualifiedName] = true
	}

	if !names["auth.Refresh"] {
		t.Fatalf("auth.Refresh not in Beside. Got: %v", b.Beside)
	}
	if !names["auth.Logout"] {
		t.Fatalf("auth.Logout not in Beside. Got: %v", b.Beside)
	}

	for _, n := range b.Beside {
		if n.QualifiedName == "auth.Refresh" || n.QualifiedName == "auth.Logout" {
			if n.Relation != "sibling" {
				t.Fatalf("expected 'sibling' for %s, got %q", n.QualifiedName, n.Relation)
			}
		}
	}
}

func TestTouchReinforcement(t *testing.T) {
	g := makeTestGraph()
	se := New(g, DefaultConfig())

	se.Touch("auth.Validate")
	se.Touch("auth.Validate")
	b := se.Touch("auth.Validate")

	if b.HitCount != 3 {
		t.Fatalf("expected 3 hits, got %d", b.HitCount)
	}
}

func TestAddScratch(t *testing.T) {
	g := makeTestGraph()
	se := New(g, DefaultConfig())

	se.Touch("auth.Validate")
	if !se.AddScratch("auth.Validate", "handles JWT validation") {
		t.Fatal("AddScratch failed")
	}
	if !se.AddScratch("auth.Validate", "called from login handler") {
		t.Fatal("second AddScratch failed")
	}

	b := se.Probe("auth.Validate")
	if len(b.Scratch) != 2 {
		t.Fatalf("expected 2 scratch notes, got %d", len(b.Scratch))
	}
}

func TestAddScratchMiss(t *testing.T) {
	g := makeTestGraph()
	se := New(g, DefaultConfig())

	if se.AddScratch("nonexistent", "note") {
		t.Fatal("expected false for miss")
	}
}

func TestEviction(t *testing.T) {
	g := makeTestGraph()
	cfg := DefaultConfig()
	cfg.MaxBuckets = 3
	se := New(g, cfg)

	se.Touch("auth.Validate")
	se.Touch("auth.Refresh")
	se.Touch("auth.Logout")
	if se.Size() != 3 {
		t.Fatalf("expected 3, got %d", se.Size())
	}

	se.Touch("db.FindUser")
	if se.Size() != 3 {
		t.Fatalf("expected 3 after eviction, got %d", se.Size())
	}

	// Oldest should be evicted
	if se.Probe("auth.Validate") != nil {
		t.Fatal("auth.Validate should have been evicted")
	}
	if se.Probe("db.FindUser") == nil {
		t.Fatal("db.FindUser should still be cached")
	}
}

func TestClear(t *testing.T) {
	g := makeTestGraph()
	se := New(g, DefaultConfig())

	se.Touch("auth.Validate")
	se.Touch("auth.Refresh")
	se.Clear()

	if se.Size() != 0 {
		t.Fatalf("expected 0 after clear, got %d", se.Size())
	}
}

func TestBucketSummary(t *testing.T) {
	g := makeTestGraph()
	se := New(g, DefaultConfig())

	se.Touch("auth.Validate")
	se.AddScratch("auth.Validate", "important function")
	b := se.Probe("auth.Validate")

	summary := b.Summary()
	for _, keyword := range []string{"auth.Validate", "ABOVE:", "BESIDE:", "BELOW:", "NOTES:"} {
		if !contains(summary, keyword) {
			t.Fatalf("summary missing %q:\n%s", keyword, summary)
		}
	}
}

func TestBuckets(t *testing.T) {
	g := makeTestGraph()
	se := New(g, DefaultConfig())

	se.Touch("auth.Validate")
	se.Touch("auth.Validate") // 2 hits
	se.Touch("auth.Refresh")  // 1 hit

	bs := se.Buckets()
	if len(bs) != 2 {
		t.Fatalf("expected 2 buckets, got %d", len(bs))
	}
	if bs[0].Pattern != "auth.Validate" {
		t.Fatalf("expected auth.Validate first, got %s", bs[0].Pattern)
	}
}

func TestConcurrentTouchProbe(t *testing.T) {
	g := makeTestGraph()
	se := New(g, DefaultConfig())

	var wg sync.WaitGroup
	patterns := []string{"auth.Validate", "auth.Refresh", "auth.Logout", "db.FindUser"}

	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			p := patterns[idx%len(patterns)]
			se.Touch(p)
			se.Probe(p)
			se.AddScratch(p, "concurrent note")
		}(i)
	}
	wg.Wait()

	if se.Size() != len(patterns) {
		t.Fatalf("expected %d buckets, got %d", len(patterns), se.Size())
	}
}

func TestContainsEdgeRelation(t *testing.T) {
	g := newTestGraph()
	g.add(1, "pkg.Auth", "Module", "auth.go", "")
	g.add(2, "pkg.Auth.Validate", "Function", "auth.go", "pkg.Auth")
	g.edge(1, 2, "CONTAINS") // Auth contains Validate

	se := New(g, DefaultConfig())
	b := se.Touch("pkg.Auth.Validate")
	if b == nil {
		t.Fatal("Touch returned nil")
	}

	// Above should show Auth as "parent" not "called_by"
	found := false
	for _, n := range b.Above {
		if n.QualifiedName == "pkg.Auth" {
			found = true
			if n.Relation != "parent" {
				t.Fatalf("expected 'parent', got %q", n.Relation)
			}
		}
	}
	if !found {
		t.Fatalf("pkg.Auth not in Above. Got: %v", b.Above)
	}
}

// ---------- helpers ----------

func contains(s, sub string) bool {
	for i := 0; i <= len(s)-len(sub); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
