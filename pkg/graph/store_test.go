package graph

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func makeTestGraph() *Graph {
	g := New()

	// auth.go: Validate function calls db.FindUser
	g.AddNode(Node{QualifiedName: "auth.go", Name: "auth.go", Kind: KindFile, FilePath: "auth.go", Language: "go"})
	g.AddNode(Node{QualifiedName: "auth.Validate", Name: "Validate", Kind: KindFunction, FilePath: "auth.go", Language: "go", ParentName: "auth"})
	g.AddNode(Node{QualifiedName: "auth.Refresh", Name: "Refresh", Kind: KindFunction, FilePath: "auth.go", Language: "go", ParentName: "auth"})

	// db.go: FindUser function
	g.AddNode(Node{QualifiedName: "db.go", Name: "db.go", Kind: KindFile, FilePath: "db.go", Language: "go"})
	g.AddNode(Node{QualifiedName: "db.FindUser", Name: "FindUser", Kind: KindFunction, FilePath: "db.go", Language: "go", ParentName: "db"})
	g.AddNode(Node{QualifiedName: "db.SaveUser", Name: "SaveUser", Kind: KindFunction, FilePath: "db.go", Language: "go", ParentName: "db"})

	// handler.go: HandleLogin calls Validate and Refresh
	g.AddNode(Node{QualifiedName: "handler.go", Name: "handler.go", Kind: KindFile, FilePath: "handler.go", Language: "go"})
	g.AddNode(Node{QualifiedName: "handler.HandleLogin", Name: "HandleLogin", Kind: KindFunction, FilePath: "handler.go", Language: "go", ParentName: "handler"})

	// Edges
	validateID := g.byName["auth.Validate"]
	refreshID := g.byName["auth.Refresh"]
	findUserID := g.byName["db.FindUser"]
	handleLoginID := g.byName["handler.HandleLogin"]

	g.AddEdge(Edge{Source: validateID, Target: findUserID, Kind: EdgeCalls})
	g.AddEdge(Edge{Source: handleLoginID, Target: validateID, Kind: EdgeCalls})
	g.AddEdge(Edge{Source: handleLoginID, Target: refreshID, Kind: EdgeCalls})

	return g
}

func TestAddNodeAndLookup(t *testing.T) {
	g := New()
	id := g.AddNode(Node{QualifiedName: "foo.Bar", Name: "Bar", Kind: KindFunction, FilePath: "foo.go", Language: "go"})

	if id == 0 {
		t.Fatal("expected non-zero ID")
	}
	if g.Size() != 1 {
		t.Fatalf("expected size 1, got %d", g.Size())
	}

	// Lookup by ID
	n := g.Node(id)
	if n == nil || n.QualifiedName != "foo.Bar" {
		t.Fatalf("unexpected node: %+v", n)
	}

	// Lookup by name
	n2 := g.NodeByName("foo.Bar")
	if n2 == nil || n2.ID != id {
		t.Fatal("NodeByName failed")
	}

	// Lookup by file
	ids := g.NodesByFile("foo.go")
	if len(ids) != 1 || ids[0] != id {
		t.Fatalf("NodesByFile: %v", ids)
	}

	// Lookup by kind
	ids = g.NodesByKind(KindFunction)
	if len(ids) != 1 || ids[0] != id {
		t.Fatalf("NodesByKind: %v", ids)
	}
}

func TestAddNodeReplace(t *testing.T) {
	g := New()
	id1 := g.AddNode(Node{QualifiedName: "foo.Bar", Name: "Bar", Kind: KindFunction, FilePath: "foo.go"})
	id2 := g.AddNode(Node{QualifiedName: "foo.Bar", Name: "Bar", Kind: KindClass, FilePath: "foo.go"})

	if id1 != id2 {
		t.Fatalf("expected same ID on replace, got %d and %d", id1, id2)
	}
	if g.Size() != 1 {
		t.Fatalf("expected size 1 after replace, got %d", g.Size())
	}
	n := g.Node(id1)
	if n.Kind != KindClass {
		t.Fatal("expected replaced node to have KindClass")
	}
}

func TestAddEdge(t *testing.T) {
	g := New()
	a := g.AddNode(Node{QualifiedName: "a", Name: "a", Kind: KindFunction, FilePath: "a.go"})
	b := g.AddNode(Node{QualifiedName: "b", Name: "b", Kind: KindFunction, FilePath: "b.go"})

	if err := g.AddEdge(Edge{Source: a, Target: b, Kind: EdgeCalls}); err != nil {
		t.Fatal(err)
	}
	if g.EdgeCount() != 1 {
		t.Fatalf("expected 1 edge, got %d", g.EdgeCount())
	}

	fwd := g.ForwardEdges(a)
	if len(fwd) != 1 || fwd[0].Target != b {
		t.Fatalf("forward edges: %v", fwd)
	}

	bwd := g.BackwardEdges(b)
	if len(bwd) != 1 || bwd[0].Source != a {
		t.Fatalf("backward edges: %v", bwd)
	}
}

func TestAddEdgeDefaultWeight(t *testing.T) {
	g := New()
	a := g.AddNode(Node{QualifiedName: "a", Name: "a", Kind: KindFunction, FilePath: "a.go"})
	b := g.AddNode(Node{QualifiedName: "b", Name: "b", Kind: KindFunction, FilePath: "b.go"})

	g.AddEdge(Edge{Source: a, Target: b, Kind: EdgeCalls})
	fwd := g.ForwardEdges(a)
	if fwd[0].Weight != 1.0 {
		t.Fatalf("expected weight 1.0, got %f", fwd[0].Weight)
	}
}

func TestAddEdgeMissingNode(t *testing.T) {
	g := New()
	a := g.AddNode(Node{QualifiedName: "a", Name: "a", Kind: KindFunction, FilePath: "a.go"})

	if err := g.AddEdge(Edge{Source: a, Target: 999, Kind: EdgeCalls}); err == nil {
		t.Fatal("expected error for missing target")
	}
	if err := g.AddEdge(Edge{Source: 999, Target: a, Kind: EdgeCalls}); err == nil {
		t.Fatal("expected error for missing source")
	}
}

func TestRemoveNode(t *testing.T) {
	g := New()
	a := g.AddNode(Node{QualifiedName: "a", Name: "a", Kind: KindFunction, FilePath: "a.go"})
	b := g.AddNode(Node{QualifiedName: "b", Name: "b", Kind: KindFunction, FilePath: "b.go"})
	g.AddEdge(Edge{Source: a, Target: b, Kind: EdgeCalls})

	g.RemoveNode(a)

	if g.Size() != 1 {
		t.Fatalf("expected 1 node after remove, got %d", g.Size())
	}
	if g.Node(a) != nil {
		t.Fatal("node a should be gone")
	}
	if g.NodeByName("a") != nil {
		t.Fatal("name lookup should be gone")
	}
	if g.EdgeCount() != 0 {
		t.Fatalf("expected 0 edges after remove, got %d", g.EdgeCount())
	}
}

func TestReplaceFile(t *testing.T) {
	g := makeTestGraph()
	origSize := g.Size()

	// Replace auth.go with new content
	newNodes := []Node{
		{QualifiedName: "auth.Login", Name: "Login", Kind: KindFunction, FilePath: "auth.go", Language: "go"},
		{QualifiedName: "auth.Logout", Name: "Logout", Kind: KindFunction, FilePath: "auth.go", Language: "go"},
	}

	g.ReplaceFile("auth.go", newNodes, nil)

	// Old auth.go nodes should be gone
	if g.NodeByName("auth.Validate") != nil {
		t.Fatal("auth.Validate should be removed")
	}
	if g.NodeByName("auth.Refresh") != nil {
		t.Fatal("auth.Refresh should be removed")
	}
	if g.NodeByName("auth.go") != nil {
		t.Fatal("auth.go file node should be removed")
	}

	// New nodes should exist
	if g.NodeByName("auth.Login") == nil {
		t.Fatal("auth.Login should exist")
	}
	if g.NodeByName("auth.Logout") == nil {
		t.Fatal("auth.Logout should exist")
	}

	// Size should reflect the swap (removed 3 auth.go nodes, added 2)
	expected := origSize - 3 + 2
	if g.Size() != expected {
		t.Fatalf("expected size %d, got %d", expected, g.Size())
	}
}

func TestImpactRadius(t *testing.T) {
	g := makeTestGraph()

	validateID := g.NodeByName("auth.Validate").ID
	results := g.ImpactRadius(validateID, 2, 500)

	// auth.Validate --calls--> db.FindUser (depth 1, forward)
	// handler.HandleLogin --calls--> auth.Validate (depth 1, backward)
	// handler.HandleLogin --calls--> auth.Refresh (depth 2 via backward then forward)

	if len(results) < 2 {
		t.Fatalf("expected at least 2 impact results, got %d", len(results))
	}

	foundFindUser := false
	foundHandleLogin := false
	for _, r := range results {
		n := g.Node(r.NodeID)
		if n.QualifiedName == "db.FindUser" {
			foundFindUser = true
			if r.Depth != 1 {
				t.Fatalf("FindUser should be depth 1, got %d", r.Depth)
			}
		}
		if n.QualifiedName == "handler.HandleLogin" {
			foundHandleLogin = true
			if r.Depth != 1 {
				t.Fatalf("HandleLogin should be depth 1, got %d", r.Depth)
			}
		}
	}

	if !foundFindUser {
		t.Fatal("expected FindUser in impact radius")
	}
	if !foundHandleLogin {
		t.Fatal("expected HandleLogin in impact radius")
	}
}

func TestImpactRadiusMaxDepth(t *testing.T) {
	g := makeTestGraph()
	validateID := g.NodeByName("auth.Validate").ID

	results := g.ImpactRadius(validateID, 1, 500)
	for _, r := range results {
		if r.Depth > 1 {
			t.Fatalf("depth %d exceeds max 1", r.Depth)
		}
	}
}

func TestImpactRadiusMaxNodes(t *testing.T) {
	g := makeTestGraph()
	validateID := g.NodeByName("auth.Validate").ID

	results := g.ImpactRadius(validateID, 10, 2)
	if len(results) > 2 {
		t.Fatalf("expected at most 2 results, got %d", len(results))
	}
}

func TestBFS(t *testing.T) {
	g := makeTestGraph()
	handleLoginID := g.NodeByName("handler.HandleLogin").ID

	path := g.BFS(handleLoginID, 5, 100)
	if len(path) < 3 {
		t.Fatalf("expected at least 3 nodes in BFS, got %d", len(path))
	}
	if path[0] != handleLoginID {
		t.Fatal("BFS should start with seed")
	}
}

func TestKeywordSearch(t *testing.T) {
	g := makeTestGraph()

	results := g.KeywordSearch("Validate", 10)
	if len(results) == 0 {
		t.Fatal("expected search results for 'Validate'")
	}

	// First result should be auth.Validate
	n := g.Node(results[0].NodeID)
	if n.QualifiedName != "auth.Validate" {
		t.Fatalf("expected auth.Validate as top result, got %s", n.QualifiedName)
	}
}

func TestKeywordSearchMultiToken(t *testing.T) {
	g := makeTestGraph()

	// "find user" should match db.FindUser (case-insensitive)
	results := g.KeywordSearch("find user", 10)
	if len(results) == 0 {
		t.Fatal("expected search results for 'find user'")
	}

	n := g.Node(results[0].NodeID)
	if n.QualifiedName != "db.FindUser" {
		t.Fatalf("expected db.FindUser, got %s", n.QualifiedName)
	}
}

func TestKeywordSearchNoMatch(t *testing.T) {
	g := makeTestGraph()

	results := g.KeywordSearch("nonexistent", 10)
	if len(results) != 0 {
		t.Fatalf("expected no results, got %d", len(results))
	}
}

func TestStats(t *testing.T) {
	g := makeTestGraph()
	s := g.Stats()

	if s.NodeCount != 8 {
		t.Fatalf("expected 8 nodes, got %d", s.NodeCount)
	}
	if s.EdgeCount != 3 {
		t.Fatalf("expected 3 edges, got %d", s.EdgeCount)
	}
	if s.FileCount != 3 {
		t.Fatalf("expected 3 files, got %d", s.FileCount)
	}
	if len(s.Languages) != 1 || s.Languages[0] != "go" {
		t.Fatalf("expected [go], got %v", s.Languages)
	}
}

func TestPersistence(t *testing.T) {
	g := makeTestGraph()

	dir := t.TempDir()
	path := filepath.Join(dir, "test.gob")

	// Save
	if err := g.Save(path); err != nil {
		t.Fatal(err)
	}

	// Verify file exists
	if _, err := os.Stat(path); err != nil {
		t.Fatal("save file not found")
	}

	// Load into fresh graph
	g2 := New()
	if err := g2.Load(path); err != nil {
		t.Fatal(err)
	}

	// Verify contents match
	if g2.Size() != g.Size() {
		t.Fatalf("size mismatch: %d vs %d", g2.Size(), g.Size())
	}
	if g2.EdgeCount() != g.EdgeCount() {
		t.Fatalf("edge count mismatch: %d vs %d", g2.EdgeCount(), g.EdgeCount())
	}

	// Verify lookups work
	n := g2.NodeByName("auth.Validate")
	if n == nil {
		t.Fatal("auth.Validate not found after load")
	}
	if n.Kind != KindFunction {
		t.Fatalf("expected KindFunction, got %v", n.Kind)
	}

	// Verify edges survived
	fwd := g2.ForwardEdges(n.ID)
	if len(fwd) != 1 {
		t.Fatalf("expected 1 forward edge from auth.Validate, got %d", len(fwd))
	}

	// Verify impact radius still works
	results := g2.ImpactRadius(n.ID, 2, 500)
	if len(results) < 2 {
		t.Fatalf("expected at least 2 impact results after load, got %d", len(results))
	}
}

func TestPersistenceLoadMissing(t *testing.T) {
	g := New()
	err := g.Load("/nonexistent/path.gob")
	if err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestConcurrentReads(t *testing.T) {
	g := makeTestGraph()
	validateID := g.NodeByName("auth.Validate").ID

	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			g.Node(validateID)
			g.NodeByName("auth.Validate")
			g.NodesByFile("auth.go")
			g.ImpactRadius(validateID, 2, 100)
			g.KeywordSearch("validate", 5)
			g.Stats()
		}()
	}
	wg.Wait()
}

func TestNodeKindString(t *testing.T) {
	if KindFunction.String() != "Function" {
		t.Fatalf("expected 'Function', got %q", KindFunction.String())
	}
}

func TestEdgeKindString(t *testing.T) {
	if EdgeCalls.String() != "CALLS" {
		t.Fatalf("expected 'CALLS', got %q", EdgeCalls.String())
	}
}

func TestEdgeKindDefaultWeight(t *testing.T) {
	if EdgeCalls.DefaultWeight() != 1.0 {
		t.Fatalf("expected 1.0, got %f", EdgeCalls.DefaultWeight())
	}
	if EdgeContains.DefaultWeight() != 0.3 {
		t.Fatalf("expected 0.3, got %f", EdgeContains.DefaultWeight())
	}
}
