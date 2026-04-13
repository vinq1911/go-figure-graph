package engram

import (
	"sync"
	"testing"

	"github.com/vinq1911/go-figure-graph/pkg/graph"
)

// Build the same test graph as graph package but return the *graph.Graph.
func makeTestGraph() *graph.Graph {
	g := graph.New()

	// handler.go
	g.AddNode(graph.Node{QualifiedName: "handler.HandleLogin", Name: "HandleLogin", Kind: graph.KindFunction, FilePath: "handler.go", Language: "go", ParentName: "handler"})

	// auth.go: three functions in same parent
	g.AddNode(graph.Node{QualifiedName: "auth.Validate", Name: "Validate", Kind: graph.KindFunction, FilePath: "auth.go", Language: "go", ParentName: "auth"})
	g.AddNode(graph.Node{QualifiedName: "auth.Refresh", Name: "Refresh", Kind: graph.KindFunction, FilePath: "auth.go", Language: "go", ParentName: "auth"})
	g.AddNode(graph.Node{QualifiedName: "auth.Logout", Name: "Logout", Kind: graph.KindFunction, FilePath: "auth.go", Language: "go", ParentName: "auth"})

	// db.go
	g.AddNode(graph.Node{QualifiedName: "db.FindUser", Name: "FindUser", Kind: graph.KindFunction, FilePath: "db.go", Language: "go", ParentName: "db"})
	g.AddNode(graph.Node{QualifiedName: "db.CheckPassword", Name: "CheckPassword", Kind: graph.KindFunction, FilePath: "db.go", Language: "go", ParentName: "db"})

	// jwt.go
	g.AddNode(graph.Node{QualifiedName: "jwt.Parse", Name: "Parse", Kind: graph.KindFunction, FilePath: "jwt.go", Language: "go", ParentName: "jwt"})

	// Edges: HandleLogin -> Validate, HandleLogin -> Refresh
	handleID := g.NodeByName("handler.HandleLogin").ID
	validateID := g.NodeByName("auth.Validate").ID
	refreshID := g.NodeByName("auth.Refresh").ID
	findUserID := g.NodeByName("db.FindUser").ID
	checkPwdID := g.NodeByName("db.CheckPassword").ID
	jwtParseID := g.NodeByName("jwt.Parse").ID

	g.AddEdge(graph.Edge{Source: handleID, Target: validateID, Kind: graph.EdgeCalls})
	g.AddEdge(graph.Edge{Source: handleID, Target: refreshID, Kind: graph.EdgeCalls})
	g.AddEdge(graph.Edge{Source: validateID, Target: findUserID, Kind: graph.EdgeCalls})
	g.AddEdge(graph.Edge{Source: validateID, Target: checkPwdID, Kind: graph.EdgeCalls})
	g.AddEdge(graph.Edge{Source: validateID, Target: jwtParseID, Kind: graph.EdgeCalls})

	return g
}

func TestTouchAndProbe(t *testing.T) {
	g := makeTestGraph()
	se := New(g, DefaultConfig())

	// Touch auth.Validate
	b := se.Touch("auth.Validate")
	if b == nil {
		t.Fatal("Touch returned nil")
	}
	if b.NodeID != g.NodeByName("auth.Validate").ID {
		t.Fatalf("wrong node ID: %d", b.NodeID)
	}
	if b.HitCount != 1 {
		t.Fatalf("expected hit count 1, got %d", b.HitCount)
	}

	// Probe should find it
	b2 := se.Probe("auth.Validate")
	if b2 == nil {
		t.Fatal("Probe returned nil")
	}
	if b2.HitCount != 2 { // Touch + Probe
		t.Fatalf("expected hit count 2, got %d", b2.HitCount)
	}
}

func TestProbeMiss(t *testing.T) {
	g := makeTestGraph()
	se := New(g, DefaultConfig())

	b := se.Probe("nonexistent")
	if b != nil {
		t.Fatal("expected nil for miss")
	}
}

func TestTouchNonexistent(t *testing.T) {
	g := makeTestGraph()
	se := New(g, DefaultConfig())

	b := se.Touch("totally.fake.thing")
	if b != nil {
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

	// Above should contain handler.HandleLogin (calls auth.Validate)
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

	// Below should contain: db.FindUser, db.CheckPassword, jwt.Parse
	names := make(map[string]bool)
	for _, n := range b.Below {
		names[n.QualifiedName] = true
	}

	expected := []string{"db.FindUser", "db.CheckPassword", "jwt.Parse"}
	for _, name := range expected {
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

	// Beside should contain auth.Refresh and auth.Logout (same file, same parent)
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

	// Siblings should be marked correctly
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
		t.Fatalf("expected 3 hits after 3 touches, got %d", b.HitCount)
	}
}

func TestAddScratch(t *testing.T) {
	g := makeTestGraph()
	se := New(g, DefaultConfig())

	se.Touch("auth.Validate")
	ok := se.AddScratch("auth.Validate", "handles JWT token validation")
	if !ok {
		t.Fatal("AddScratch failed")
	}
	ok = se.AddScratch("auth.Validate", "called from login handler")
	if !ok {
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

	ok := se.AddScratch("nonexistent", "note")
	if ok {
		t.Fatal("expected AddScratch to return false for miss")
	}
}

func TestEviction(t *testing.T) {
	g := makeTestGraph()
	cfg := DefaultConfig()
	cfg.MaxBuckets = 3
	se := New(g, cfg)

	// Fill to capacity
	se.Touch("auth.Validate")
	se.Touch("auth.Refresh")
	se.Touch("auth.Logout")
	if se.Size() != 3 {
		t.Fatalf("expected 3 buckets, got %d", se.Size())
	}

	// Touch a 4th pattern -> should evict oldest
	se.Touch("db.FindUser")
	if se.Size() != 3 {
		t.Fatalf("expected 3 buckets after eviction, got %d", se.Size())
	}

	// The first touched (auth.Validate) should be evicted since it has oldest LastHit
	b := se.Probe("auth.Validate")
	if b != nil {
		t.Fatal("auth.Validate should have been evicted")
	}

	// Newest should still be there
	b = se.Probe("db.FindUser")
	if b == nil {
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
	if se.Probe("auth.Validate") != nil {
		t.Fatal("expected nil after clear")
	}
}

func TestBucketSummary(t *testing.T) {
	g := makeTestGraph()
	se := New(g, DefaultConfig())

	se.Touch("auth.Validate")
	se.AddScratch("auth.Validate", "important function")
	b := se.Probe("auth.Validate")

	summary := b.Summary()
	if summary == "" {
		t.Fatal("empty summary")
	}
	// Should contain key sections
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
	// Most-hit first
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

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(s) > 0 && containsStr(s, sub))
}

func containsStr(s, sub string) bool {
	for i := 0; i <= len(s)-len(sub); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
