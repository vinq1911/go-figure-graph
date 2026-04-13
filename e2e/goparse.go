// Package e2e provides end-to-end testing infrastructure.
//
// goparse.go: Real Go source parser using go/ast that produces graph nodes
// and edges. This is both the test harness parser AND a preview of what
// internal/lang will become for production.
package e2e

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"

	"github.com/vinq1911/go-figure-graph/pkg/graph"
)

// ParseResult holds extracted nodes and edges from a Go file.
type ParseResult struct {
	FilePath  string
	Nodes     []graph.Node
	Edges     []graph.Edge
	callEdges []callEdge // deferred resolution: source/target by qualified name
}

// ParseGoFile extracts structural entities and call relationships from
// a single Go source file using go/ast.
func ParseGoFile(filePath string) (*ParseResult, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, filePath, nil, parser.AllErrors)
	if err != nil {
		return nil, err
	}

	result := &ParseResult{FilePath: filePath}
	pkg := ""
	if f.Name != nil {
		pkg = f.Name.Name
	}

	// File node
	result.Nodes = append(result.Nodes, graph.Node{
		QualifiedName: filePath,
		Name:          filepath.Base(filePath),
		Kind:          graph.KindFile,
		FilePath:      filePath,
		Language:      "go",
	})

	// Walk declarations
	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			result.extractFunc(d, fset, pkg, filePath)
		case *ast.GenDecl:
			result.extractGenDecl(d, fset, pkg, filePath)
		}
	}

	// Walk imports
	for _, imp := range f.Imports {
		path := strings.Trim(imp.Path.Value, `"`)
		result.Nodes = append(result.Nodes, graph.Node{
			QualifiedName: "import:" + path,
			Name:          filepath.Base(path),
			Kind:          graph.KindModule,
			FilePath:      filePath,
			Language:      "go",
		})
	}

	return result, nil
}

func (r *ParseResult) extractFunc(d *ast.FuncDecl, fset *token.FileSet, pkg, filePath string) {
	name := d.Name.Name
	parent := pkg

	// Method receiver
	if d.Recv != nil && len(d.Recv.List) > 0 {
		recvType := exprName(d.Recv.List[0].Type)
		if recvType != "" {
			parent = pkg + "." + recvType
		}
	}

	qualName := parent + "." + name

	// Params
	var params []string
	if d.Type.Params != nil {
		for _, p := range d.Type.Params.List {
			typeName := exprName(p.Type)
			for _, n := range p.Names {
				params = append(params, n.Name+" "+typeName)
			}
			if len(p.Names) == 0 {
				params = append(params, typeName)
			}
		}
	}

	// Return type
	var retType string
	if d.Type.Results != nil {
		var rets []string
		for _, r := range d.Type.Results.List {
			rets = append(rets, exprName(r.Type))
		}
		retType = strings.Join(rets, ", ")
	}

	kind := graph.KindFunction
	isTest := strings.HasPrefix(name, "Test") || strings.HasPrefix(name, "Benchmark")
	if isTest {
		kind = graph.KindTest
	}

	pos := fset.Position(d.Pos())
	end := fset.Position(d.End())

	node := graph.Node{
		QualifiedName: qualName,
		Name:          name,
		Kind:          kind,
		FilePath:      filePath,
		LineStart:     pos.Line,
		LineEnd:       end.Line,
		Language:      "go",
		ParentName:    parent,
		Params:        strings.Join(params, ", "),
		ReturnType:    retType,
		IsTest:        isTest,
	}
	r.Nodes = append(r.Nodes, node)

	// Extract calls from function body
	if d.Body != nil {
		r.extractCalls(d.Body, qualName, pkg, filePath)
	}
}

func (r *ParseResult) extractGenDecl(d *ast.GenDecl, fset *token.FileSet, pkg, filePath string) {
	for _, spec := range d.Specs {
		switch s := spec.(type) {
		case *ast.TypeSpec:
			pos := fset.Position(s.Pos())
			end := fset.Position(s.End())

			kind := graph.KindType
			switch s.Type.(type) {
			case *ast.InterfaceType:
				kind = graph.KindInterface
			case *ast.StructType:
				kind = graph.KindClass
			}

			r.Nodes = append(r.Nodes, graph.Node{
				QualifiedName: pkg + "." + s.Name.Name,
				Name:          s.Name.Name,
				Kind:          kind,
				FilePath:      filePath,
				LineStart:     pos.Line,
				LineEnd:       end.Line,
				Language:      "go",
				ParentName:    pkg,
			})

		case *ast.ValueSpec:
			for _, name := range s.Names {
				pos := fset.Position(name.Pos())
				kind := graph.KindVariable
				if d.Tok == token.CONST {
					kind = graph.KindConstant
				}
				r.Nodes = append(r.Nodes, graph.Node{
					QualifiedName: pkg + "." + name.Name,
					Name:          name.Name,
					Kind:          kind,
					FilePath:      filePath,
					LineStart:     pos.Line,
					LineEnd:       pos.Line,
					Language:      "go",
					ParentName:    pkg,
				})
			}
		}
	}
}

func (r *ParseResult) extractCalls(body *ast.BlockStmt, callerQual, pkg, filePath string) {
	ast.Inspect(body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}

		targetName := ""
		switch fn := call.Fun.(type) {
		case *ast.Ident:
			// Local function call: resolve to same package
			targetName = pkg + "." + fn.Name
		case *ast.SelectorExpr:
			// pkg.Func or receiver.Method
			if ident, ok := fn.X.(*ast.Ident); ok {
				targetName = ident.Name + "." + fn.Sel.Name
			}
		}

		if targetName != "" {
			r.Edges = append(r.Edges, graph.Edge{
				// Source/Target are placeholder node IDs (0).
				// They get resolved by qualified name in the graph builder.
				Kind: graph.EdgeCalls,
			})
			// Store as temporary edge with names (resolved later)
			r.Edges[len(r.Edges)-1] = graph.Edge{
				Kind: graph.EdgeCalls,
			}
			// We need a way to store source/target names. Use a parallel slice.
			r.callEdges = append(r.callEdges, callEdge{
				sourceName: callerQual,
				targetName: targetName,
			})
		}
		return true
	})
}

type callEdge struct {
	sourceName string
	targetName string
}

// ParseGoDir parses all .go files in a directory tree and builds a graph.
func ParseGoDir(root string, g *graph.Graph) (ParseStats, error) {
	var stats ParseStats

	var results []*ParseResult
	var allCallEdges []callEdge

	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil // skip errors
		}
		if info.IsDir() {
			base := filepath.Base(path)
			if base == ".git" || base == "vendor" || base == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		// Make path relative to root
		relPath, _ := filepath.Rel(root, path)

		result, err := ParseGoFile(path)
		if err != nil {
			stats.ParseErrors++
			return nil
		}
		// Fix file paths to be relative
		for i := range result.Nodes {
			if result.Nodes[i].FilePath == path {
				result.Nodes[i].FilePath = relPath
			}
			if result.Nodes[i].QualifiedName == path {
				result.Nodes[i].QualifiedName = relPath
			}
		}
		result.FilePath = relPath
		results = append(results, result)
		allCallEdges = append(allCallEdges, result.callEdges...)
		stats.FilesParsed++
		return nil
	})
	if err != nil {
		return stats, err
	}

	// Phase 1: Insert all nodes
	for _, r := range results {
		for _, n := range r.Nodes {
			g.AddNode(n)
			stats.NodesCreated++
		}
	}

	// Phase 2: Resolve and insert call edges
	for _, ce := range allCallEdges {
		srcNode := g.NodeByName(ce.sourceName)
		tgtNode := g.NodeByName(ce.targetName)
		if srcNode != nil && tgtNode != nil {
			g.AddEdge(graph.Edge{
				Source: srcNode.ID,
				Target: tgtNode.ID,
				Kind:   graph.EdgeCalls,
			})
			stats.EdgesCreated++
		} else {
			stats.EdgesUnresolved++
		}
	}

	return stats, nil
}

// ParseStats tracks parsing metrics.
type ParseStats struct {
	FilesParsed     int
	ParseErrors     int
	NodesCreated    int
	EdgesCreated    int
	EdgesUnresolved int
}

// exprName extracts a human-readable type name from an AST expression.
func exprName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.SelectorExpr:
		return exprName(t.X) + "." + t.Sel.Name
	case *ast.StarExpr:
		return "*" + exprName(t.X)
	case *ast.ArrayType:
		return "[]" + exprName(t.Elt)
	case *ast.MapType:
		return "map[" + exprName(t.Key) + "]" + exprName(t.Value)
	case *ast.InterfaceType:
		return "interface{}"
	case *ast.Ellipsis:
		if t.Elt != nil {
			return "..." + exprName(t.Elt)
		}
		return "..."
	case *ast.FuncType:
		return "func"
	case *ast.ChanType:
		return "chan " + exprName(t.Value)
	default:
		return "unknown"
	}
}
