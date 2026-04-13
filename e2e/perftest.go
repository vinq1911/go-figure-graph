package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/vinq1911/go-figure-graph/pkg/engram"
	"github.com/vinq1911/go-figure-graph/pkg/field"
	"github.com/vinq1911/go-figure-graph/pkg/graph"
)

// PerfReport captures all benchmark results for a single repo.
type PerfReport struct {
	RepoName string
	RepoPath string

	// Parse
	ParseDuration time.Duration
	ParseStats    ParseStats

	// Graph stats
	GraphStats graph.Stats
	GraphBytes int64 // serialized size

	// Latencies (averaged over N iterations)
	ImpactRadiusP50 time.Duration
	ImpactRadiusP95 time.Duration
	ImpactRadiusP99 time.Duration
	BFSP50          time.Duration
	BFSP95          time.Duration
	KeywordSearchP50 time.Duration
	KeywordSearchP95 time.Duration
	SaveDuration     time.Duration
	LoadDuration     time.Duration

	// Engram
	EngramTouchColdP50 time.Duration
	EngramTouchColdP95 time.Duration
	EngramProbeCachedP50 time.Duration
	EngramProbeCachedP95 time.Duration
	EngramBucketsFilled  int

	// Field (InsaneSearch FHRR)
	FieldIndexP50      time.Duration
	FieldIndexP95      time.Duration
	FieldProbeP50      time.Duration
	FieldProbeP95      time.Duration
	FieldIndexTotalDur time.Duration
	FieldSize          int
	HeapAfterFieldMB   float64

	// Concurrency
	ConcurrentOpsPerSec float64
	ConcurrentGoroutines int
	ConcurrentDuration   time.Duration

	// Memory
	HeapAllocMB float64
	HeapAfterParseMB float64
	HeapAfterEngramMB float64
}

// RunPerfBenchmark runs the full benchmark suite against a repo path.
func RunPerfBenchmark(name, repoPath string) (*PerfReport, error) {
	r := &PerfReport{
		RepoName: name,
		RepoPath: repoPath,
	}

	// Force GC before starting
	runtime.GC()
	var m0 runtime.MemStats
	runtime.ReadMemStats(&m0)

	// --- Parse ---
	g := graph.New()
	start := time.Now()
	stats, err := ParseGoDir(repoPath, g)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", name, err)
	}
	r.ParseDuration = time.Since(start)
	r.ParseStats = stats
	r.GraphStats = g.Stats()

	runtime.GC()
	var m1 runtime.MemStats
	runtime.ReadMemStats(&m1)
	r.HeapAfterParseMB = float64(m1.HeapAlloc) / 1024 / 1024

	// --- Save/Load ---
	tmpPath := filepath.Join(os.TempDir(), fmt.Sprintf("gfg-bench-%s.gob", name))
	defer os.Remove(tmpPath)

	start = time.Now()
	g.Save(tmpPath)
	r.SaveDuration = time.Since(start)

	fi, _ := os.Stat(tmpPath)
	if fi != nil {
		r.GraphBytes = fi.Size()
	}

	g2 := graph.New()
	start = time.Now()
	g2.Load(tmpPath)
	r.LoadDuration = time.Since(start)

	// --- Find good seed nodes for benchmarks ---
	allFuncs := g.NodesByKind(graph.KindFunction)
	// Pick functions with edges for meaningful traversal
	var seedsWithEdges []uint32
	for _, id := range allFuncs {
		fwd := g.ForwardEdges(id)
		bwd := g.BackwardEdges(id)
		if len(fwd)+len(bwd) > 0 {
			seedsWithEdges = append(seedsWithEdges, id)
		}
	}
	if len(seedsWithEdges) == 0 {
		seedsWithEdges = allFuncs
	}

	// --- ImpactRadius benchmark ---
	if len(seedsWithEdges) > 0 {
		latencies := benchmarkOp(1000, func() {
			seed := seedsWithEdges[time.Now().UnixNano()%int64(len(seedsWithEdges))]
			g.ImpactRadius(seed, 3, 500)
		})
		r.ImpactRadiusP50 = percentile(latencies, 50)
		r.ImpactRadiusP95 = percentile(latencies, 95)
		r.ImpactRadiusP99 = percentile(latencies, 99)
	}

	// --- BFS benchmark ---
	if len(seedsWithEdges) > 0 {
		latencies := benchmarkOp(1000, func() {
			seed := seedsWithEdges[time.Now().UnixNano()%int64(len(seedsWithEdges))]
			g.BFS(seed, 10, 500)
		})
		r.BFSP50 = percentile(latencies, 50)
		r.BFSP95 = percentile(latencies, 95)
	}

	// --- KeywordSearch benchmark ---
	searchTerms := []string{"New", "Get", "Set", "Handle", "Test", "Create", "Add", "Remove"}
	{
		latencies := benchmarkOp(500, func() {
			term := searchTerms[time.Now().UnixNano()%int64(len(searchTerms))]
			g.KeywordSearch(term, 10)
		})
		r.KeywordSearchP50 = percentile(latencies, 50)
		r.KeywordSearchP95 = percentile(latencies, 95)
	}

	// --- Engram benchmarks ---
	adapter := &engram.GraphAdapter{G: g}

	// Cold touch
	{
		var touchLatencies []time.Duration
		for i := 0; i < min(len(allFuncs), 200); i++ {
			n := g.Node(allFuncs[i])
			if n == nil {
				continue
			}
			se := engram.New(adapter, engram.DefaultConfig()) // fresh engram each time
			start := time.Now()
			se.Touch(n.QualifiedName)
			touchLatencies = append(touchLatencies, time.Since(start))
		}
		if len(touchLatencies) > 0 {
			sort.Slice(touchLatencies, func(i, j int) bool { return touchLatencies[i] < touchLatencies[j] })
			r.EngramTouchColdP50 = percentile(touchLatencies, 50)
			r.EngramTouchColdP95 = percentile(touchLatencies, 95)
		}
	}

	// Cached probe
	{
		se := engram.New(adapter, engram.DefaultConfig())
		// Prime cache
		var names []string
		for i := 0; i < min(len(allFuncs), 500); i++ {
			n := g.Node(allFuncs[i])
			if n == nil {
				continue
			}
			se.Touch(n.QualifiedName)
			names = append(names, n.QualifiedName)
		}
		r.EngramBucketsFilled = se.Size()

		if len(names) > 0 {
			latencies := benchmarkOp(10000, func() {
				name := names[time.Now().UnixNano()%int64(len(names))]
				se.Probe(name)
			})
			r.EngramProbeCachedP50 = percentile(latencies, 50)
			r.EngramProbeCachedP95 = percentile(latencies, 95)
		}

		runtime.GC()
		var m2 runtime.MemStats
		runtime.ReadMemStats(&m2)
		r.HeapAfterEngramMB = float64(m2.HeapAlloc) / 1024 / 1024
	}

	// --- Field (InsaneSearch FHRR) benchmarks ---
	{
		f := field.New()
		allNodes := g.AllNodes()

		// Index all nodes
		start = time.Now()
		f.IndexBatch(allNodes)
		r.FieldIndexTotalDur = time.Since(start)
		r.FieldSize = f.Size()

		// Per-node index latency
		{
			var indexLatencies []time.Duration
			f2 := field.New()
			for i := 0; i < min(len(allNodes), 200); i++ {
				start := time.Now()
				f2.Index(allNodes[i])
				indexLatencies = append(indexLatencies, time.Since(start))
			}
			sort.Slice(indexLatencies, func(i, j int) bool { return indexLatencies[i] < indexLatencies[j] })
			r.FieldIndexP50 = percentile(indexLatencies, 50)
			r.FieldIndexP95 = percentile(indexLatencies, 95)
		}

		// Probe latency (FHRR search vs KeywordSearch)
		{
			latencies := benchmarkOp(500, func() {
				term := searchTerms[time.Now().UnixNano()%int64(len(searchTerms))]
				f.Search(term, 10)
			})
			r.FieldProbeP50 = percentile(latencies, 50)
			r.FieldProbeP95 = percentile(latencies, 95)
		}

		runtime.GC()
		var mf runtime.MemStats
		runtime.ReadMemStats(&mf)
		r.HeapAfterFieldMB = float64(mf.HeapAlloc) / 1024 / 1024
	}

	// --- Concurrent stress ---
	{
		goroutines := 50
		opsPerG := 100
		se := engram.New(adapter, engram.DefaultConfig())

		var funcNames []string
		for _, id := range allFuncs {
			n := g.Node(id)
			if n != nil {
				funcNames = append(funcNames, n.QualifiedName)
			}
		}
		if len(funcNames) == 0 {
			funcNames = []string{"dummy"}
		}

		var wg sync.WaitGroup
		start := time.Now()
		for i := 0; i < goroutines; i++ {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				for j := 0; j < opsPerG; j++ {
					idx := (id*opsPerG + j) % len(funcNames)
					name := funcNames[idx]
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

		totalOps := goroutines * opsPerG * 4
		r.ConcurrentOpsPerSec = float64(totalOps) / elapsed.Seconds()
		r.ConcurrentGoroutines = goroutines
		r.ConcurrentDuration = elapsed
	}

	// Final memory
	runtime.GC()
	var mFinal runtime.MemStats
	runtime.ReadMemStats(&mFinal)
	r.HeapAllocMB = float64(mFinal.HeapAlloc) / 1024 / 1024

	return r, nil
}

func benchmarkOp(n int, op func()) []time.Duration {
	latencies := make([]time.Duration, n)
	for i := 0; i < n; i++ {
		start := time.Now()
		op()
		latencies[i] = time.Since(start)
	}
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	return latencies
}

func percentile(sorted []time.Duration, pct int) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	idx := (len(sorted) * pct) / 100
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

// FormatReport produces a human-readable text report.
func (r *PerfReport) FormatReport() string {
	var sb strings.Builder

	sb.WriteString(fmt.Sprintf("=== %s ===\n", r.RepoName))
	sb.WriteString(fmt.Sprintf("Path: %s\n", r.RepoPath))
	sb.WriteString(fmt.Sprintf("Files: %d  Nodes: %d  Edges: %d (resolved) + %d (unresolved)\n",
		r.ParseStats.FilesParsed, r.ParseStats.NodesCreated,
		r.ParseStats.EdgesCreated, r.ParseStats.EdgesUnresolved))
	sb.WriteString(fmt.Sprintf("Functions: %d  Types: %d  Tests: %d\n",
		r.GraphStats.KindCounts[graph.KindFunction],
		r.GraphStats.KindCounts[graph.KindClass]+r.GraphStats.KindCounts[graph.KindInterface]+r.GraphStats.KindCounts[graph.KindType],
		r.GraphStats.KindCounts[graph.KindTest]))
	sb.WriteString(fmt.Sprintf("Languages: %v\n\n", r.GraphStats.Languages))

	sb.WriteString("Latency:\n")
	sb.WriteString(fmt.Sprintf("  Parse:              %v\n", r.ParseDuration))
	sb.WriteString(fmt.Sprintf("  ImpactRadius p50:   %v\n", r.ImpactRadiusP50))
	sb.WriteString(fmt.Sprintf("  ImpactRadius p95:   %v\n", r.ImpactRadiusP95))
	sb.WriteString(fmt.Sprintf("  ImpactRadius p99:   %v\n", r.ImpactRadiusP99))
	sb.WriteString(fmt.Sprintf("  BFS p50:            %v\n", r.BFSP50))
	sb.WriteString(fmt.Sprintf("  BFS p95:            %v\n", r.BFSP95))
	sb.WriteString(fmt.Sprintf("  KeywordSearch p50:  %v\n", r.KeywordSearchP50))
	sb.WriteString(fmt.Sprintf("  KeywordSearch p95:  %v\n", r.KeywordSearchP95))
	sb.WriteString(fmt.Sprintf("  Engram Touch p50:   %v\n", r.EngramTouchColdP50))
	sb.WriteString(fmt.Sprintf("  Engram Touch p95:   %v\n", r.EngramTouchColdP95))
	sb.WriteString(fmt.Sprintf("  Engram Probe p50:   %v\n", r.EngramProbeCachedP50))
	sb.WriteString(fmt.Sprintf("  Engram Probe p95:   %v\n", r.EngramProbeCachedP95))
	sb.WriteString(fmt.Sprintf("  Field Index p50:    %v\n", r.FieldIndexP50))
	sb.WriteString(fmt.Sprintf("  Field Index p95:    %v\n", r.FieldIndexP95))
	sb.WriteString(fmt.Sprintf("  Field Probe p50:    %v  (vs KeywordSearch p50: %v)\n", r.FieldProbeP50, r.KeywordSearchP50))
	sb.WriteString(fmt.Sprintf("  Field Probe p95:    %v\n", r.FieldProbeP95))
	sb.WriteString(fmt.Sprintf("  Save:               %v\n", r.SaveDuration))
	sb.WriteString(fmt.Sprintf("  Load:               %v\n\n", r.LoadDuration))

	sb.WriteString("Storage:\n")
	sb.WriteString(fmt.Sprintf("  Serialized: %d bytes (%.1f KB)\n\n", r.GraphBytes, float64(r.GraphBytes)/1024))

	sb.WriteString("Memory:\n")
	sb.WriteString(fmt.Sprintf("  After parse:  %.1f MB\n", r.HeapAfterParseMB))
	sb.WriteString(fmt.Sprintf("  After field:  %.1f MB  (field indexed %d thoughts in %v)\n", r.HeapAfterFieldMB, r.FieldSize, r.FieldIndexTotalDur))
	sb.WriteString(fmt.Sprintf("  After engram: %.1f MB\n", r.HeapAfterEngramMB))
	sb.WriteString(fmt.Sprintf("  Final heap:   %.1f MB\n\n", r.HeapAllocMB))

	sb.WriteString("Concurrency:\n")
	sb.WriteString(fmt.Sprintf("  %d goroutines: %.0f ops/sec (%v)\n",
		r.ConcurrentGoroutines, r.ConcurrentOpsPerSec, r.ConcurrentDuration))
	sb.WriteString(fmt.Sprintf("  Engram buckets: %d\n", r.EngramBucketsFilled))

	return sb.String()
}
