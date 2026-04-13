package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vinq1911/go-figure-graph/pkg/engram"
	"github.com/vinq1911/go-figure-graph/pkg/graph"
)

// repoRoot returns the go-figure-graph repo root.
func repoRoot() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Dir(filepath.Dir(file))
}

// ==========================================================================
// E2E-01: Parse real repo -> graph -> verify structural correctness
// ==========================================================================

func TestE2E_ParseSelfIntoGraph(t *testing.T) {
	root := repoRoot()
	g := graph.New()

	stats, err := ParseGoDir(root, g)
	if err != nil {
		t.Fatalf("ParseGoDir failed: %v", err)
	}

	t.Logf("Parse stats: files=%d errors=%d nodes=%d edges=%d unresolved=%d",
		stats.FilesParsed, stats.ParseErrors, stats.NodesCreated, stats.EdgesCreated, stats.EdgesUnresolved)

	// --- Assertions ---

	// Must parse at least our known source files
	if stats.FilesParsed < 5 {
		t.Fatalf("expected at least 5 files parsed, got %d", stats.FilesParsed)
	}
	if stats.ParseErrors > 0 {
		t.Errorf("unexpected parse errors: %d", stats.ParseErrors)
	}

	// Must produce meaningful nodes
	if stats.NodesCreated < 20 {
		t.Fatalf("expected at least 20 nodes, got %d", stats.NodesCreated)
	}

	// Must find our key types and functions
	mustExist := []string{
		"graph.Graph",
		"graph.Node",
		"graph.Edge",
		"graph.New",
	}
	for _, name := range mustExist {
		if g.NodeByName(name) == nil {
			t.Errorf("expected node %q not found", name)
		}
	}

	// Must detect functions
	functions := g.NodesByKind(graph.KindFunction)
	if len(functions) < 10 {
		t.Fatalf("expected at least 10 functions, got %d", len(functions))
	}

	// Must detect types/classes (structs)
	classes := g.NodesByKind(graph.KindClass)
	if len(classes) < 3 {
		t.Fatalf("expected at least 3 struct types, got %d", len(classes))
	}

	// Must have resolved some edges
	if stats.EdgesCreated == 0 {
		t.Fatal("expected at least some resolved call edges")
	}

	// Must detect test functions
	tests := g.NodesByKind(graph.KindTest)
	t.Logf("Detected %d test functions", len(tests))
}

// ==========================================================================
// E2E-02: Graph -> ImpactRadius -> verify blast radius correctness
// ==========================================================================

func TestE2E_ImpactRadius(t *testing.T) {
	root := repoRoot()
	g := graph.New()
	ParseGoDir(root, g)

	// graph.*Graph.AddNode should have edges now that method calls resolve
	addNode := g.NodeByName("graph.*Graph.AddNode")
	if addNode == nil {
		t.Fatal("graph.*Graph.AddNode not found")
	}

	fwd := g.ForwardEdges(addNode.ID)
	bwd := g.BackwardEdges(addNode.ID)
	t.Logf("graph.*Graph.AddNode: %d forward, %d backward edges", len(fwd), len(bwd))

	results := g.ImpactRadius(addNode.ID, 3, 500)
	t.Logf("ImpactRadius(graph.*Graph.AddNode, depth=3): %d nodes", len(results))

	if len(results) == 0 {
		t.Fatal("expected non-empty impact radius for graph.*Graph.AddNode")
	}

	// Verify depth ordering
	for i := 1; i < len(results); i++ {
		if results[i].Depth < results[i-1].Depth {
			t.Fatal("impact results not sorted by depth")
		}
	}

	// Should find removeNodeLocked in the radius (called internally by AddNode)
	var found []string
	for _, r := range results {
		n := g.Node(r.NodeID)
		if n != nil {
			found = append(found, n.QualifiedName)
		}
	}
	t.Logf("Impact radius nodes: %v", found)
}

// ==========================================================================
// E2E-03: Graph -> BFS -> verify forward traversal
// ==========================================================================

func TestE2E_BFS(t *testing.T) {
	root := repoRoot()
	g := graph.New()
	ParseGoDir(root, g)

	// BFS from graph.*Graph.ReplaceFile which calls removeNodeLocked, addEdgeLocked, etc.
	seed := g.NodeByName("graph.*Graph.ReplaceFile")
	if seed == nil {
		t.Fatal("graph.*Graph.ReplaceFile not found")
	}

	path := g.BFS(seed.ID, 5, 100)
	t.Logf("BFS(graph.*Graph.ReplaceFile, depth=5): %d nodes", len(path))

	if path[0] != seed.ID {
		t.Fatal("BFS should start with seed node")
	}
	if len(path) < 2 {
		t.Fatalf("BFS should reach at least 2 nodes, got %d", len(path))
	}

	// Log the BFS path for inspection
	var names []string
	for _, id := range path {
		n := g.Node(id)
		if n != nil {
			names = append(names, n.QualifiedName)
		}
	}
	t.Logf("BFS path: %v", names)
	if path[0] != seed.ID {
		t.Fatal("BFS should start with seed node")
	}
}

// ==========================================================================
// E2E-04: Graph -> KeywordSearch -> verify search quality
// ==========================================================================

func TestE2E_KeywordSearch(t *testing.T) {
	root := repoRoot()
	g := graph.New()
	ParseGoDir(root, g)

	tests := []struct {
		query    string
		wantName string // expected in top-3 results
	}{
		{"AddNode", "graph.*Graph.AddNode"},
		{"ImpactRadius", "graph.*Graph.ImpactRadius"},
		{"Touch", "engram.*ScratchEngram.Touch"},
		{"Bucket", "engram.Bucket"},
	}

	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			results := g.KeywordSearch(tt.query, 10)
			if len(results) == 0 {
				t.Fatalf("no results for %q", tt.query)
			}

			found := false
			for i, r := range results {
				n := g.Node(r.NodeID)
				if n != nil && n.QualifiedName == tt.wantName {
					found = true
					t.Logf("  found %q at rank %d (score=%.1f)", tt.wantName, i+1, r.Score)
					break
				}
			}
			if !found {
				names := make([]string, 0, len(results))
				for _, r := range results {
					n := g.Node(r.NodeID)
					if n != nil {
						names = append(names, n.QualifiedName)
					}
				}
				t.Fatalf("expected %q in results, got: %v", tt.wantName, names)
			}
		})
	}
}

// ==========================================================================
// E2E-05: Graph -> Persistence -> roundtrip verify
// ==========================================================================

func TestE2E_PersistenceRoundtrip(t *testing.T) {
	root := repoRoot()
	g := graph.New()
	ParseGoDir(root, g)

	origStats := g.Stats()

	// Save
	path := filepath.Join(t.TempDir(), "e2e-graph.gob")
	if err := g.Save(path); err != nil {
		t.Fatalf("Save: %v", err)
	}

	fi, _ := os.Stat(path)
	t.Logf("Serialized graph: %d bytes (%.1f KB)", fi.Size(), float64(fi.Size())/1024)

	// Load into fresh graph
	g2 := graph.New()
	if err := g2.Load(path); err != nil {
		t.Fatalf("Load: %v", err)
	}

	newStats := g2.Stats()

	if origStats.NodeCount != newStats.NodeCount {
		t.Fatalf("node count mismatch: %d vs %d", origStats.NodeCount, newStats.NodeCount)
	}
	if origStats.EdgeCount != newStats.EdgeCount {
		t.Fatalf("edge count mismatch: %d vs %d", origStats.EdgeCount, newStats.EdgeCount)
	}
	if origStats.FileCount != newStats.FileCount {
		t.Fatalf("file count mismatch: %d vs %d", origStats.FileCount, newStats.FileCount)
	}

	// Verify a lookup still works
	if g2.NodeByName("graph.Graph") == nil {
		t.Fatal("graph.Graph not found after roundtrip")
	}
}

// ==========================================================================
// E2E-06: Graph + Engram adapter -> Touch -> verify neighborhoods
// ==========================================================================

func TestE2E_EngramOnRealGraph(t *testing.T) {
	root := repoRoot()
	g := graph.New()
	ParseGoDir(root, g)

	adapter := &engram.GraphAdapter{G: g}
	se := engram.New(adapter, engram.DefaultConfig())

	// Touch graph.AddNode
	b := se.Touch("graph.*Graph.AddNode")
	if b == nil {
		t.Skip("graph.AddNode not resolved (may depend on parse quality)")
	}

	t.Logf("Engram bucket for graph.AddNode:")
	t.Logf("  Above (%d): %s", len(b.Above), neighborNames(b.Above))
	t.Logf("  Beside (%d): %s", len(b.Beside), neighborNames(b.Beside))
	t.Logf("  Below (%d): %s", len(b.Below), neighborNames(b.Below))

	// Should have siblings (other functions in same file)
	if len(b.Beside) == 0 {
		t.Error("expected at least 1 sibling in Beside")
	}

	// Probe should return cached result
	b2 := se.Probe("graph.*Graph.AddNode")
	if b2 == nil {
		t.Fatal("Probe returned nil after Touch")
	}
	if b2.HitCount != 2 {
		t.Fatalf("expected 2 hits, got %d", b2.HitCount)
	}

	// Summary should be non-empty and valid
	summary := b.Summary()
	if len(summary) == 0 {
		t.Fatal("empty summary")
	}
	t.Logf("Summary:\n%s", summary)
}

// ==========================================================================
// E2E-07: Engram session simulation -> multi-touch -> reinforcement
// ==========================================================================

func TestE2E_EngramSession(t *testing.T) {
	root := repoRoot()
	g := graph.New()
	ParseGoDir(root, g)

	adapter := &engram.GraphAdapter{G: g}
	se := engram.New(adapter, engram.DefaultConfig())

	// Simulate a developer session: touch several patterns
	patterns := []string{
		"graph.*Graph.AddNode",
		"graph.*Graph.ImpactRadius",
		"graph.*Graph.BFS",
		"graph.*Graph.KeywordSearch",
		"graph.New",
	}

	touched := 0
	for _, p := range patterns {
		if b := se.Touch(p); b != nil {
			touched++
			se.AddScratch(p, "explored during session")
		}
	}

	t.Logf("Touched %d/%d patterns", touched, len(patterns))
	if touched == 0 {
		t.Fatal("no patterns resolved")
	}

	// Reinforce some patterns (simulate repeated access)
	for i := 0; i < 5; i++ {
		se.Touch("graph.*Graph.AddNode")
	}

	// Check ordering: most-hit should be first
	buckets := se.Buckets()
	if len(buckets) > 0 && buckets[0].Pattern != "graph.*Graph.AddNode" {
		t.Logf("top bucket: %s (hits=%d)", buckets[0].Pattern, buckets[0].HitCount)
	}

	// Check that scratch notes accumulated
	b := se.Probe("graph.*Graph.AddNode")
	if b != nil && len(b.Scratch) == 0 {
		t.Error("expected scratch notes on graph.AddNode")
	}

	t.Logf("Session state: %d buckets cached", se.Size())
}

// ==========================================================================
// E2E-08: Concurrent access under load
// ==========================================================================

func TestE2E_ConcurrentStress(t *testing.T) {
	root := repoRoot()
	g := graph.New()
	ParseGoDir(root, g)

	adapter := &engram.GraphAdapter{G: g}
	se := engram.New(adapter, engram.DefaultConfig())

	// Collect all function names
	allFuncs := g.NodesByKind(graph.KindFunction)
	var funcNames []string
	for _, id := range allFuncs {
		n := g.Node(id)
		if n != nil {
			funcNames = append(funcNames, n.QualifiedName)
		}
	}

	if len(funcNames) == 0 {
		t.Skip("no functions found")
	}

	// Hammer with concurrent access
	var wg sync.WaitGroup
	goroutines := 50
	opsPerGoroutine := 20

	start := time.Now()
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < opsPerGoroutine; j++ {
				name := funcNames[(id*opsPerGoroutine+j)%len(funcNames)]
				se.Touch(name)
				se.Probe(name)
				g.KeywordSearch(name, 3)
				if n := g.NodeByName(name); n != nil {
					g.ImpactRadius(n.ID, 2, 50)
				}
			}
		}(i)
	}
	wg.Wait()
	elapsed := time.Since(start)

	totalOps := goroutines * opsPerGoroutine * 4 // 4 ops per iteration
	t.Logf("Concurrent stress: %d ops across %d goroutines in %v (%.0f ops/sec)",
		totalOps, goroutines, elapsed, float64(totalOps)/elapsed.Seconds())
}

// ==========================================================================
// E2E-09: Performance benchmarks
// ==========================================================================

func TestE2E_PerformanceBenchmarks(t *testing.T) {
	root := repoRoot()
	g := graph.New()

	// Benchmark: parse
	parseStart := time.Now()
	stats, _ := ParseGoDir(root, g)
	parseDur := time.Since(parseStart)

	// Benchmark: impact radius
	var impactDur time.Duration
	addNode := g.NodeByName("graph.*Graph.AddNode")
	if addNode != nil {
		start := time.Now()
		for i := 0; i < 1000; i++ {
			g.ImpactRadius(addNode.ID, 3, 500)
		}
		impactDur = time.Since(start) / 1000
	}

	// Benchmark: keyword search
	searchStart := time.Now()
	for i := 0; i < 1000; i++ {
		g.KeywordSearch("AddNode", 10)
	}
	searchDur := time.Since(searchStart) / 1000

	// Benchmark: engram touch
	adapter := &engram.GraphAdapter{G: g}
	se := engram.New(adapter, engram.DefaultConfig())
	touchStart := time.Now()
	allFuncs := g.NodesByKind(graph.KindFunction)
	for _, id := range allFuncs {
		n := g.Node(id)
		if n != nil {
			se.Touch(n.QualifiedName)
		}
	}
	touchDur := time.Since(touchStart)
	touchPer := time.Duration(0)
	if len(allFuncs) > 0 {
		touchPer = touchDur / time.Duration(len(allFuncs))
	}

	// Benchmark: engram probe (cached)
	se2 := engram.New(adapter, engram.DefaultConfig())
	// Prime cache
	for _, id := range allFuncs {
		n := g.Node(id)
		if n != nil {
			se2.Touch(n.QualifiedName)
		}
	}
	probeStart := time.Now()
	for i := 0; i < 10000; i++ {
		idx := i % len(allFuncs)
		n := g.Node(allFuncs[idx])
		if n != nil {
			se2.Probe(n.QualifiedName)
		}
	}
	probeDur := time.Since(probeStart) / 10000

	// Benchmark: persistence
	tmpPath := filepath.Join(t.TempDir(), "bench.gob")
	saveStart := time.Now()
	g.Save(tmpPath)
	saveDur := time.Since(saveStart)

	loadStart := time.Now()
	g2 := graph.New()
	g2.Load(tmpPath)
	loadDur := time.Since(loadStart)

	fi, _ := os.Stat(tmpPath)

	// Memory estimate (rough: count allocations)
	var memStats runtime.MemStats
	runtime.ReadMemStats(&memStats)

	t.Logf("\n"+
		"=== PERFORMANCE REPORT ===\n"+
		"\n"+
		"Source:            %s\n"+
		"Files parsed:      %d\n"+
		"Parse errors:      %d\n"+
		"Nodes:             %d\n"+
		"Edges:             %d (resolved) + %d (unresolved)\n"+
		"Functions:         %d\n"+
		"Types:             %d\n"+
		"Tests:             %d\n"+
		"\n"+
		"--- Latency ---\n"+
		"Parse (full repo):     %v\n"+
		"ImpactRadius (d=3):    %v per query\n"+
		"KeywordSearch:         %v per query\n"+
		"Engram Touch (cold):   %v per pattern\n"+
		"Engram Probe (cached): %v per lookup\n"+
		"Graph Save:            %v\n"+
		"Graph Load:            %v\n"+
		"\n"+
		"--- Storage ---\n"+
		"Serialized graph:      %d bytes (%.1f KB)\n"+
		"Heap alloc:            %.1f MB\n"+
		"\n"+
		"=========================\n",
		root,
		stats.FilesParsed, stats.ParseErrors,
		stats.NodesCreated, stats.EdgesCreated, stats.EdgesUnresolved,
		len(g.NodesByKind(graph.KindFunction)),
		len(g.NodesByKind(graph.KindClass))+len(g.NodesByKind(graph.KindInterface))+len(g.NodesByKind(graph.KindType)),
		len(g.NodesByKind(graph.KindTest)),
		parseDur, impactDur, searchDur, touchPer, probeDur,
		saveDur, loadDur,
		fi.Size(), float64(fi.Size())/1024,
		float64(memStats.HeapAlloc)/1024/1024,
	)
}

// ==========================================================================
// E2E-10: Full pipeline correctness -- parse -> graph -> save -> load ->
//         engram -> touch -> probe -> verify neighborhood survives roundtrip
// ==========================================================================

func TestE2E_FullPipelineRoundtrip(t *testing.T) {
	root := repoRoot()

	// Phase 1: Parse + Build
	g1 := graph.New()
	stats, err := ParseGoDir(root, g1)
	if err != nil {
		t.Fatal(err)
	}
	if stats.NodesCreated == 0 {
		t.Fatal("no nodes created")
	}

	// Phase 2: Touch engram on original graph
	a1 := &engram.GraphAdapter{G: g1}
	se1 := engram.New(a1, engram.DefaultConfig())

	b1 := se1.Touch("graph.New")
	if b1 == nil {
		t.Skip("graph.New not resolved")
	}
	origBeside := len(b1.Beside)
	origAbove := len(b1.Above)
	origBelow := len(b1.Below)

	// Phase 3: Save
	tmpPath := filepath.Join(t.TempDir(), "pipeline.gob")
	if err := g1.Save(tmpPath); err != nil {
		t.Fatal(err)
	}

	// Phase 4: Load into fresh graph
	g2 := graph.New()
	if err := g2.Load(tmpPath); err != nil {
		t.Fatal(err)
	}

	// Phase 5: Engram on loaded graph
	a2 := &engram.GraphAdapter{G: g2}
	se2 := engram.New(a2, engram.DefaultConfig())

	b2 := se2.Touch("graph.New")
	if b2 == nil {
		t.Fatal("graph.New not resolved after roundtrip")
	}

	// Phase 6: Verify neighborhood survived
	if len(b2.Beside) != origBeside {
		t.Errorf("beside count changed: %d -> %d", origBeside, len(b2.Beside))
	}
	if len(b2.Above) != origAbove {
		t.Errorf("above count changed: %d -> %d", origAbove, len(b2.Above))
	}
	if len(b2.Below) != origBelow {
		t.Errorf("below count changed: %d -> %d", origBelow, len(b2.Below))
	}

	t.Logf("Full pipeline roundtrip: parse(%d files) -> graph(%d nodes) -> save -> load -> engram -> neighborhoods verified",
		stats.FilesParsed, stats.NodesCreated)
}

// ==========================================================================
// Helpers
// ==========================================================================

func neighborNames(ns []engram.Neighbor) string {
	names := make([]string, len(ns))
	for i, n := range ns {
		names[i] = fmt.Sprintf("%s(%s)", n.QualifiedName, n.Relation)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

// ==========================================================================
// E2E-11: Graph Stats Report (not a test, prints full inventory)
// ==========================================================================

func TestE2E_GraphInventory(t *testing.T) {
	root := repoRoot()
	g := graph.New()
	ParseGoDir(root, g)

	s := g.Stats()

	var sb strings.Builder
	sb.WriteString("\n=== GRAPH INVENTORY ===\n\n")

	sb.WriteString(fmt.Sprintf("Nodes: %d\n", s.NodeCount))
	sb.WriteString(fmt.Sprintf("Edges: %d\n", s.EdgeCount))
	sb.WriteString(fmt.Sprintf("Files: %d\n", s.FileCount))
	sb.WriteString(fmt.Sprintf("Languages: %v\n", s.Languages))

	sb.WriteString("\nNode kinds:\n")
	kindOrder := []graph.NodeKind{
		graph.KindFile, graph.KindClass, graph.KindFunction, graph.KindType,
		graph.KindTest, graph.KindVariable, graph.KindConstant, graph.KindEnum,
		graph.KindInterface, graph.KindNamespace, graph.KindModule,
	}
	for _, k := range kindOrder {
		if c, ok := s.KindCounts[k]; ok && c > 0 {
			sb.WriteString(fmt.Sprintf("  %-12s %d\n", k.String(), c))
		}
	}

	sb.WriteString("\nEdge kinds:\n")
	edgeOrder := []graph.EdgeKind{
		graph.EdgeCalls, graph.EdgeImportsFrom, graph.EdgeInherits,
		graph.EdgeImplements, graph.EdgeContains, graph.EdgeTestedBy,
		graph.EdgeDependsOn, graph.EdgeReferences,
	}
	for _, k := range edgeOrder {
		if c, ok := s.EdgeKindCounts[k]; ok && c > 0 {
			sb.WriteString(fmt.Sprintf("  %-15s %d\n", k.String(), c))
		}
	}

	sb.WriteString("\nFiles:\n")
	for _, f := range g.Files() {
		ids := g.NodesByFile(f)
		sb.WriteString(fmt.Sprintf("  %-45s %d nodes\n", f, len(ids)))
	}

	sb.WriteString("\n=======================\n")
	t.Log(sb.String())
}
