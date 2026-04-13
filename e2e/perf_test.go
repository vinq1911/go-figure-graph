package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"testing"
	"time"
)

// Benchmark repos: set via env or use defaults.
// To run: go test ./e2e/ -run TestPerf -v -timeout 300s
func benchRepos() []struct{ name, path string } {
	repos := []struct{ name, path string }{
		{"go-figure-graph", repoRoot()},
	}

	// Add external repos if they exist
	candidates := []struct{ name, path string }{
		{"gin", "/tmp/gfg-bench/gin"},
		{"prometheus", "/tmp/gfg-bench/prometheus"},
		{"hugo", "/tmp/gfg-bench/hugo"},
	}
	for _, c := range candidates {
		if fi, err := os.Stat(c.path); err == nil && fi.IsDir() {
			repos = append(repos, c)
		}
	}
	return repos
}

func TestPerf_AllRepos(t *testing.T) {
	repos := benchRepos()
	if len(repos) < 2 {
		t.Log("WARNING: only self-repo available. Clone benchmark repos to /tmp/gfg-bench/ for full results.")
	}

	var reports []*PerfReport

	for _, repo := range repos {
		t.Run(repo.name, func(t *testing.T) {
			t.Logf("Benchmarking %s at %s...", repo.name, repo.path)
			report, err := RunPerfBenchmark(repo.name, repo.path)
			if err != nil {
				t.Fatalf("benchmark failed: %v", err)
			}
			reports = append(reports, report)
			t.Log("\n" + report.FormatReport())
		})
	}

	// Write JSON results for PDF generation
	if len(reports) > 0 {
		jsonPath := "/tmp/gfg-perf-results.json"
		f, err := os.Create(jsonPath)
		if err == nil {
			enc := json.NewEncoder(f)
			enc.SetIndent("", "  ")
			enc.Encode(reports)
			f.Close()
			t.Logf("Results written to %s", jsonPath)
		}
	}

	// Print comparison table
	if len(reports) > 1 {
		t.Log("\n" + formatComparisonTable(reports))
	}
}

func formatComparisonTable(reports []*PerfReport) string {
	header := fmt.Sprintf("%-20s %8s %8s %8s %12s %12s %12s %12s %12s %10s\n",
		"Repo", "Files", "Nodes", "Edges", "Parse", "KW Search", "FHRR Probe", "Engram", "Field idx", "Heap MB")
	sep := ""
	for i := 0; i < len(header)-1; i++ {
		sep += "-"
	}
	sep += "\n"

	result := "=== SCALING COMPARISON ===\n" + header + sep

	for _, r := range reports {
		result += fmt.Sprintf("%-20s %8d %8d %8d %12v %12v %12v %12v %12v %10.1f\n",
			r.RepoName,
			r.ParseStats.FilesParsed,
			r.ParseStats.NodesCreated,
			r.ParseStats.EdgesCreated,
			r.ParseDuration.Round(100*time.Microsecond),
			r.KeywordSearchP50,
			r.FieldProbeP50,
			r.EngramProbeCachedP50,
			r.FieldIndexTotalDur.Round(100*time.Microsecond),
			r.HeapAfterFieldMB,
		)
	}

	result += sep
	result += fmt.Sprintf("Platform: %s/%s, Go %s, CPUs: %d\n",
		runtime.GOOS, runtime.GOARCH, runtime.Version(), runtime.NumCPU())

	return result
}
