package graph

// NodeKind classifies a code entity.
type NodeKind uint8

const (
	KindFile      NodeKind = iota + 1
	KindClass
	KindFunction
	KindType
	KindTest
	KindVariable
	KindConstant
	KindEnum
	KindInterface
	KindNamespace
	KindModule
)

var kindNames = [...]string{
	KindFile:      "File",
	KindClass:     "Class",
	KindFunction:  "Function",
	KindType:      "Type",
	KindTest:      "Test",
	KindVariable:  "Variable",
	KindConstant:  "Constant",
	KindEnum:      "Enum",
	KindInterface: "Interface",
	KindNamespace: "Namespace",
	KindModule:    "Module",
}

func (k NodeKind) String() string {
	if int(k) < len(kindNames) {
		return kindNames[k]
	}
	return "Unknown"
}

// EdgeKind classifies a relationship between two code entities.
type EdgeKind uint8

const (
	EdgeCalls       EdgeKind = iota + 1
	EdgeImportsFrom
	EdgeInherits
	EdgeImplements
	EdgeContains
	EdgeTestedBy
	EdgeDependsOn
	EdgeReferences
)

// DefaultWeight returns the default traversal weight for an edge kind.
func (k EdgeKind) DefaultWeight() float32 {
	switch k {
	case EdgeCalls:
		return 1.0
	case EdgeImportsFrom:
		return 0.5
	case EdgeInherits:
		return 0.8
	case EdgeImplements:
		return 0.7
	case EdgeContains:
		return 0.3
	case EdgeTestedBy:
		return 0.4
	case EdgeDependsOn:
		return 0.6
	case EdgeReferences:
		return 0.3
	default:
		return 0.5
	}
}

var edgeKindNames = [...]string{
	EdgeCalls:       "CALLS",
	EdgeImportsFrom: "IMPORTS_FROM",
	EdgeInherits:    "INHERITS",
	EdgeImplements:  "IMPLEMENTS",
	EdgeContains:    "CONTAINS",
	EdgeTestedBy:    "TESTED_BY",
	EdgeDependsOn:   "DEPENDS_ON",
	EdgeReferences:  "REFERENCES",
}

func (k EdgeKind) String() string {
	if int(k) < len(edgeKindNames) {
		return edgeKindNames[k]
	}
	return "UNKNOWN"
}

// Node is a code entity extracted from source via tree-sitter.
type Node struct {
	ID            uint32
	QualifiedName string   // e.g. "pkg/auth.Validate"
	Name          string   // e.g. "Validate"
	Kind          NodeKind
	FilePath      string
	LineStart     int
	LineEnd       int
	Language      string
	ParentName    string
	Params        string // serialized parameter list
	ReturnType    string
	IsTest        bool
	FileHash      string            // SHA256 for incremental update
	Extra         map[string]string // extension metadata
}

// Edge is a directed relationship between two nodes.
type Edge struct {
	Source uint32
	Target uint32
	Kind   EdgeKind
	Weight float32
}

// ImpactResult is returned by impact radius queries.
type ImpactResult struct {
	NodeID uint32
	Depth  int
}

// SearchResult is returned by keyword search.
type SearchResult struct {
	NodeID uint32
	Score  float32
}

// Stats holds aggregate graph statistics.
type Stats struct {
	NodeCount      int
	EdgeCount      int
	FileCount      int
	Languages      []string
	KindCounts     map[NodeKind]int
	EdgeKindCounts map[EdgeKind]int
}
