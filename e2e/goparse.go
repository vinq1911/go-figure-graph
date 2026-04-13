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
	callEdges []callEdge
	// Scope: tracks variable -> type mappings for call resolution
	// Built during function body parsing.
	varTypes map[string]string // var name -> type qualified name (e.g. "g" -> "graph.*Graph")
}

type callEdge struct {
	sourceName string
	targetName string
	kind       graph.EdgeKind
}

// fileScope tracks declarations within a file for cross-reference.
type fileScope struct {
	pkg       string
	filePath  string
	types     map[string]string // short type name -> qualified (e.g. "Graph" -> "graph.Graph")
	funcs     map[string]string // short func name -> qualified
	imports   map[string]string // import alias/last-segment -> full import path
	receivers map[string]string // method qualified name -> receiver type qualified name
}

func newFileScope(pkg, filePath string) *fileScope {
	return &fileScope{
		pkg:       pkg,
		filePath:  filePath,
		types:     make(map[string]string),
		funcs:     make(map[string]string),
		imports:   make(map[string]string),
		receivers: make(map[string]string),
	}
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

	scope := newFileScope(pkg, filePath)

	// File node
	fileQual := filePath
	result.Nodes = append(result.Nodes, graph.Node{
		QualifiedName: fileQual,
		Name:          filepath.Base(filePath),
		Kind:          graph.KindFile,
		FilePath:      filePath,
		Language:      "go",
	})

	// Pass 1: Collect imports
	for _, imp := range f.Imports {
		path := strings.Trim(imp.Path.Value, `"`)
		alias := filepath.Base(path)
		if imp.Name != nil {
			alias = imp.Name.Name
		}
		scope.imports[alias] = path

		result.Nodes = append(result.Nodes, graph.Node{
			QualifiedName: "import:" + path,
			Name:          filepath.Base(path),
			Kind:          graph.KindModule,
			FilePath:      filePath,
			Language:      "go",
		})

		// IMPORTS_FROM edge: file -> import
		result.callEdges = append(result.callEdges, callEdge{
			sourceName: fileQual,
			targetName: "import:" + path,
			kind:       graph.EdgeImportsFrom,
		})
	}

	// Pass 2: Collect type names (needed for method resolution)
	for _, decl := range f.Decls {
		if gd, ok := decl.(*ast.GenDecl); ok {
			for _, spec := range gd.Specs {
				if ts, ok := spec.(*ast.TypeSpec); ok {
					qual := pkg + "." + ts.Name.Name
					scope.types[ts.Name.Name] = qual
				}
			}
		}
	}

	// Pass 3: Extract all declarations
	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			result.extractFunc(d, fset, scope)
		case *ast.GenDecl:
			result.extractGenDecl(d, fset, scope)
		}
	}

	// Pass 4: CONTAINS edges -- file contains top-level decls
	for _, n := range result.Nodes {
		if n.FilePath == filePath && n.QualifiedName != fileQual && n.ParentName == pkg {
			result.callEdges = append(result.callEdges, callEdge{
				sourceName: fileQual,
				targetName: n.QualifiedName,
				kind:       graph.EdgeContains,
			})
		}
	}

	return result, nil
}

func (r *ParseResult) extractFunc(d *ast.FuncDecl, fset *token.FileSet, scope *fileScope) {
	name := d.Name.Name
	parent := scope.pkg
	recvTypeQual := "" // e.g. "graph.*Graph"

	// Method receiver
	if d.Recv != nil && len(d.Recv.List) > 0 {
		recvExpr := d.Recv.List[0].Type
		recvTypeName := baseTypeName(recvExpr) // strips * -> "Graph"
		recvTypeRaw := exprName(recvExpr)      // preserves * -> "*Graph"

		if qual, ok := scope.types[recvTypeName]; ok {
			// parent = "graph.*Graph" or "graph.Graph"
			if strings.HasPrefix(recvTypeRaw, "*") {
				parent = scope.pkg + ".*" + recvTypeName
			} else {
				parent = qual
			}
			recvTypeQual = parent
		} else {
			parent = scope.pkg + "." + recvTypeRaw
			recvTypeQual = parent
		}
	}

	qualName := parent + "." + name

	// Track receiver for method resolution
	if recvTypeQual != "" {
		scope.receivers[qualName] = recvTypeQual
		// CONTAINS edge: type contains method
		r.callEdges = append(r.callEdges, callEdge{
			sourceName: recvTypeQual,
			targetName: qualName,
			kind:       graph.EdgeContains,
		})
	}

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
		for _, ret := range d.Type.Results.List {
			rets = append(rets, exprName(ret.Type))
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
		FilePath:      scope.filePath,
		LineStart:     pos.Line,
		LineEnd:       end.Line,
		Language:      "go",
		ParentName:    parent,
		Params:        strings.Join(params, ", "),
		ReturnType:    retType,
		IsTest:        isTest,
	}
	r.Nodes = append(r.Nodes, node)
	scope.funcs[name] = qualName

	// Extract calls from function body
	if d.Body != nil {
		// Build var->type map for this function body
		varTypes := make(map[string]string)

		// Receiver variable
		if d.Recv != nil && len(d.Recv.List) > 0 {
			for _, recvName := range d.Recv.List[0].Names {
				varTypes[recvName.Name] = recvTypeQual
			}
		}

		// Parameters with known types
		if d.Type.Params != nil {
			for _, p := range d.Type.Params.List {
				typeName := baseTypeName(p.Type)
				typeQual := ""
				if q, ok := scope.types[typeName]; ok {
					if strings.HasPrefix(exprName(p.Type), "*") {
						typeQual = scope.pkg + ".*" + typeName
					} else {
						typeQual = q
					}
				}
				if typeQual != "" {
					for _, n := range p.Names {
						varTypes[n.Name] = typeQual
					}
				}
			}
		}

		r.extractCalls(d.Body, qualName, scope, varTypes)
	}
}

func (r *ParseResult) extractGenDecl(d *ast.GenDecl, fset *token.FileSet, scope *fileScope) {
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
				QualifiedName: scope.pkg + "." + s.Name.Name,
				Name:          s.Name.Name,
				Kind:          kind,
				FilePath:      scope.filePath,
				LineStart:     pos.Line,
				LineEnd:       end.Line,
				Language:      "go",
				ParentName:    scope.pkg,
			})

		case *ast.ValueSpec:
			for _, name := range s.Names {
				pos := fset.Position(name.Pos())
				kind := graph.KindVariable
				if d.Tok == token.CONST {
					kind = graph.KindConstant
				}
				r.Nodes = append(r.Nodes, graph.Node{
					QualifiedName: scope.pkg + "." + name.Name,
					Name:          name.Name,
					Kind:          kind,
					FilePath:      scope.filePath,
					LineStart:     pos.Line,
					LineEnd:       pos.Line,
					Language:      "go",
					ParentName:    scope.pkg,
				})
			}
		}
	}
}

func (r *ParseResult) extractCalls(body *ast.BlockStmt, callerQual string, scope *fileScope, varTypes map[string]string) {
	// Also scan for short var declarations (:=) to track local types
	ast.Inspect(body, func(n ast.Node) bool {
		switch stmt := n.(type) {
		case *ast.AssignStmt:
			// Track var := expr type assignments for composite literals and function returns
			if stmt.Tok.String() == ":=" {
				for i, lhs := range stmt.Lhs {
					if ident, ok := lhs.(*ast.Ident); ok && i < len(stmt.Rhs) {
						if compLit, ok := stmt.Rhs[i].(*ast.CompositeLit); ok {
							typeName := baseTypeName(compLit.Type)
							if q, ok := scope.types[typeName]; ok {
								ptrPrefix := ""
								if un, ok := stmt.Rhs[i].(*ast.UnaryExpr); ok && un.Op.String() == "&" {
									ptrPrefix = "*"
								}
								_ = ptrPrefix
								varTypes[ident.Name] = q
							}
						}
						if un, ok := stmt.Rhs[i].(*ast.UnaryExpr); ok && un.Op.String() == "&" {
							if compLit, ok := un.X.(*ast.CompositeLit); ok {
								typeName := baseTypeName(compLit.Type)
								if q, ok := scope.types[typeName]; ok {
									varTypes[ident.Name] = scope.pkg + ".*" + typeName
									_ = q
								}
							}
						}
					}
				}
			}
		case *ast.CallExpr:
			targetName := ""

			switch fn := stmt.Fun.(type) {
			case *ast.Ident:
				// Local function call: e.g. removeNodeLocked(id)
				// Try same-package resolution
				if q, ok := scope.funcs[fn.Name]; ok {
					targetName = q
				} else {
					targetName = scope.pkg + "." + fn.Name
				}

			case *ast.SelectorExpr:
				if ident, ok := fn.X.(*ast.Ident); ok {
					// Case 1: receiver.Method() -- e.g. g.AddNode(), se.assembleAbove()
					if recvType, ok := varTypes[ident.Name]; ok {
						targetName = recvType + "." + fn.Sel.Name
					} else if _, ok := scope.imports[ident.Name]; ok {
						// Case 2: import.Func() -- e.g. fmt.Println(), sort.Slice()
						targetName = ident.Name + "." + fn.Sel.Name
					} else {
						// Case 3: unknown receiver -- best-effort
						targetName = ident.Name + "." + fn.Sel.Name
					}
				}
			}

			if targetName != "" {
				r.callEdges = append(r.callEdges, callEdge{
					sourceName: callerQual,
					targetName: targetName,
					kind:       graph.EdgeCalls,
				})
			}
		}
		return true
	})
}

// ParseGoDir parses all .go files in a directory tree and builds a graph.
func ParseGoDir(root string, g *graph.Graph) (ParseStats, error) {
	var stats ParseStats

	var results []*ParseResult
	var allCallEdges []callEdge

	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			base := filepath.Base(path)
			if base == ".git" || base == "vendor" || base == "node_modules" || base == ".claude" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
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
		// Fix call edges referencing absolute file paths
		for i := range result.callEdges {
			if result.callEdges[i].sourceName == path {
				result.callEdges[i].sourceName = relPath
			}
			if result.callEdges[i].targetName == path {
				result.callEdges[i].targetName = relPath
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

	// Phase 2: Resolve and insert edges
	for _, ce := range allCallEdges {
		srcNode := g.NodeByName(ce.sourceName)
		tgtNode := g.NodeByName(ce.targetName)
		if srcNode != nil && tgtNode != nil {
			g.AddEdge(graph.Edge{
				Source: srcNode.ID,
				Target: tgtNode.ID,
				Kind:   ce.kind,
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

// baseTypeName strips pointer/slice wrappers to get the base type name.
func baseTypeName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.StarExpr:
		return baseTypeName(t.X)
	case *ast.SelectorExpr:
		return t.Sel.Name
	case *ast.ArrayType:
		return baseTypeName(t.Elt)
	default:
		return ""
	}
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
