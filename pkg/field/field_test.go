package field

import (
	"sync"
	"testing"

	"github.com/vinq1911/go-figure-graph/pkg/graph"
)

func makeTestNodes() []*graph.Node {
	return []*graph.Node{
		{ID: 1, QualifiedName: "auth.Validate", Name: "Validate", Kind: graph.KindFunction, FilePath: "auth.go", Language: "go", ParentName: "auth"},
		{ID: 2, QualifiedName: "auth.Refresh", Name: "Refresh", Kind: graph.KindFunction, FilePath: "auth.go", Language: "go", ParentName: "auth"},
		{ID: 3, QualifiedName: "auth.Logout", Name: "Logout", Kind: graph.KindFunction, FilePath: "auth.go", Language: "go", ParentName: "auth"},
		{ID: 4, QualifiedName: "db.FindUser", Name: "FindUser", Kind: graph.KindFunction, FilePath: "db.go", Language: "go", ParentName: "db"},
		{ID: 5, QualifiedName: "db.SaveUser", Name: "SaveUser", Kind: graph.KindFunction, FilePath: "db.go", Language: "go", ParentName: "db"},
		{ID: 6, QualifiedName: "handler.HandleLogin", Name: "HandleLogin", Kind: graph.KindFunction, FilePath: "handler.go", Language: "go", ParentName: "handler"},
		{ID: 7, QualifiedName: "model.User", Name: "User", Kind: graph.KindClass, FilePath: "model.go", Language: "go", ParentName: "model"},
		{ID: 8, QualifiedName: "jwt.Parse", Name: "Parse", Kind: graph.KindFunction, FilePath: "jwt.go", Language: "go", ParentName: "jwt"},
		{ID: 9, QualifiedName: "config.MaxRetries", Name: "MaxRetries", Kind: graph.KindConstant, FilePath: "config.go", Language: "go", ParentName: "config"},
		{ID: 10, QualifiedName: "main.main", Name: "main", Kind: graph.KindFunction, FilePath: "main.go", Language: "go", ParentName: "main"},
	}
}

func TestIndexAndSearch(t *testing.T) {
	f := New()
	nodes := makeTestNodes()
	f.IndexBatch(nodes)

	if f.Size() != len(nodes) {
		t.Fatalf("expected %d thoughts, got %d", len(nodes), f.Size())
	}

	// Search for "Validate" should find auth.Validate
	results := f.Search("Validate", 5)
	if len(results) == 0 {
		t.Fatal("expected results for 'Validate'")
	}

	// The top result should be node 1 (auth.Validate) — it has "Validate" as its name
	found := false
	for _, r := range results {
		if r.NodeID == 1 {
			found = true
			t.Logf("auth.Validate found at score=%.4f", r.Score)
			break
		}
	}
	if !found {
		t.Fatalf("auth.Validate not in results: %v", results)
	}
}

func TestSearchByParentDotName(t *testing.T) {
	f := New()
	f.IndexBatch(makeTestNodes())

	// Dotted query: "db.FindUser" should strongly match node 4
	results := f.Search("db.FindUser", 5)
	if len(results) == 0 {
		t.Fatal("expected results for 'db.FindUser'")
	}

	found := false
	for _, r := range results {
		if r.NodeID == 4 {
			found = true
			t.Logf("db.FindUser found at score=%.4f", r.Score)
			break
		}
	}
	if !found {
		t.Fatalf("db.FindUser not in results: %v", results)
	}
}

func TestSearchPartialName(t *testing.T) {
	f := New()
	f.IndexBatch(makeTestNodes())

	// "User" should match FindUser, SaveUser, and the User class
	results := f.Search("User", 10)
	if len(results) == 0 {
		t.Fatal("expected results for 'User'")
	}

	// Should find at least FindUser (4), SaveUser (5), or User (7)
	nodeIDs := make(map[uint32]bool)
	for _, r := range results {
		nodeIDs[r.NodeID] = true
	}

	userRelated := 0
	for _, id := range []uint32{4, 5, 7} {
		if nodeIDs[id] {
			userRelated++
		}
	}
	if userRelated == 0 {
		t.Fatalf("none of FindUser/SaveUser/User found in results: %v", results)
	}
	t.Logf("Found %d user-related nodes in results", userRelated)
}

func TestSearchEmptyQuery(t *testing.T) {
	f := New()
	f.IndexBatch(makeTestNodes())

	results := f.Search("", 5)
	if len(results) != 0 {
		t.Fatalf("expected no results for empty query, got %d", len(results))
	}
}

func TestReinforce(t *testing.T) {
	f := New()
	nodes := makeTestNodes()
	f.IndexBatch(nodes)

	ok := f.Reinforce(1, 0.5)
	if !ok {
		t.Fatal("Reinforce returned false for indexed node")
	}

	ok = f.Reinforce(999, 0.5) // non-existent
	if ok {
		t.Fatal("Reinforce should return false for non-existent node")
	}
}

func TestReinforceFile(t *testing.T) {
	f := New()
	f.IndexBatch(makeTestNodes())

	// Reinforce all nodes in auth.go (IDs 1, 2, 3)
	f.ReinforceFile([]uint32{1, 2, 3}, 0.3)
	// Should not panic; verify it didn't error
}

func TestSalience(t *testing.T) {
	// main function should get salience 1.0
	mainNode := &graph.Node{ID: 10, Name: "main", Kind: graph.KindFunction}
	s := nodeSalience(mainNode)
	if s != 1.0 {
		t.Fatalf("expected salience 1.0 for main, got %f", s)
	}

	// Handler should get 1.0
	handlerNode := &graph.Node{ID: 6, Name: "HandleLogin", Kind: graph.KindFunction}
	s = nodeSalience(handlerNode)
	if s != 1.0 {
		t.Fatalf("expected salience 1.0 for handler, got %f", s)
	}

	// Exported function
	exportedNode := &graph.Node{ID: 1, Name: "Validate", Kind: graph.KindFunction}
	s = nodeSalience(exportedNode)
	if s != 0.8 {
		t.Fatalf("expected salience 0.8 for exported, got %f", s)
	}

	// Constant
	constNode := &graph.Node{ID: 9, Name: "MaxRetries", Kind: graph.KindConstant}
	s = nodeSalience(constNode)
	if s != 0.3 {
		t.Fatalf("expected salience 0.3 for constant, got %f", s)
	}
}

func TestSplitNameTokens(t *testing.T) {
	tests := []struct {
		input string
		want  int // expected token count (0 means nil/single)
	}{
		{"FindUser", 2},     // Find, User
		{"HandleLogin", 2},  // Handle, Login
		{"find_user", 2},    // find, user
		{"Save", 0},         // single token
		{"", 0},
		{"HTMLParser", 2},   // HTML, Parser
	}

	for _, tt := range tests {
		tokens := splitNameTokens(tt.input)
		if tt.want == 0 {
			if tokens != nil {
				t.Errorf("splitNameTokens(%q) = %v, want nil", tt.input, tokens)
			}
		} else if len(tokens) < tt.want {
			t.Errorf("splitNameTokens(%q) = %v, want at least %d tokens", tt.input, tokens, tt.want)
		}
	}
}

func TestBuildCue(t *testing.T) {
	reg := NewRegistry(42)

	// Normal query
	cue := BuildCue("FindUser", reg)
	var zero [512]complex64 // D=512 in harness mode
	if cue == zero {
		t.Fatal("expected non-zero cue for 'FindUser'")
	}

	// Dotted query
	cue2 := BuildCue("db.FindUser", reg)
	if cue2 == zero {
		t.Fatal("expected non-zero cue for 'db.FindUser'")
	}

	// Empty query
	cue3 := BuildCue("", reg)
	if cue3 != zero {
		t.Fatal("expected zero cue for empty query")
	}
}

func TestConcurrentIndexSearch(t *testing.T) {
	f := New()
	nodes := makeTestNodes()

	var wg sync.WaitGroup
	// Concurrent indexing
	for _, n := range nodes {
		wg.Add(1)
		go func(node *graph.Node) {
			defer wg.Done()
			f.Index(node)
		}(n)
	}
	wg.Wait()

	if f.Size() != len(nodes) {
		t.Fatalf("expected %d after concurrent index, got %d", len(nodes), f.Size())
	}

	// Concurrent searching
	queries := []string{"Validate", "User", "Handle", "Parse", "main"}
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			q := queries[idx%len(queries)]
			f.Search(q, 5)
		}(i)
	}
	wg.Wait()
}

func TestReIndex(t *testing.T) {
	f := New()
	node := &graph.Node{ID: 1, QualifiedName: "auth.Validate", Name: "Validate", Kind: graph.KindFunction, FilePath: "auth.go", Language: "go"}

	f.Index(node)
	if f.Size() != 1 {
		t.Fatalf("expected 1, got %d", f.Size())
	}

	// Re-index same node (simulates update)
	node.Name = "ValidateToken"
	f.Index(node)

	// Size should still be 1 (old thought + new thought in store, but mapping updated)
	// Actually InsaneSearch store doesn't remove old thoughts on re-insert,
	// so size may be 2 in the store, but our mapping correctly points to the new one
	results := f.Search("ValidateToken", 3)
	found := false
	for _, r := range results {
		if r.NodeID == 1 {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("re-indexed node not found by new name")
	}
}

func TestRegistryDeterminism(t *testing.T) {
	r1 := NewRegistry(42)
	r2 := NewRegistry(42)

	v1 := r1.HashVec("hello")
	v2 := r2.HashVec("hello")

	if v1 != v2 {
		t.Fatal("same seed + same string should produce identical vectors")
	}

	v3 := r1.HashVec("world")
	if v1 == v3 {
		t.Fatal("different strings should produce different vectors")
	}
}
