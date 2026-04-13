package field

import (
	"strings"
	"unicode"

	is "github.com/vinq1911/insanesearch"

	"github.com/vinq1911/go-figure-graph/pkg/graph"
)

// Encode converts a graph node into an InsaneSearch Thought by binding
// role-filler pairs and superposing them into a semantic core.
//
// The encoding captures: file path, node kind, name, parent scope, and language.
// Weights reflect relative importance for search relevance.
func Encode(node *graph.Node, reg *Registry) *is.Thought {
	var vecs []is.ComplexVec
	var weights []float32

	// File path (weight 0.8)
	if node.FilePath != "" {
		vecs = append(vecs, is.Bind(reg.Role(RoleFile), reg.HashVec(node.FilePath)))
		weights = append(weights, 0.8)
	}

	// Node kind (weight 1.0)
	vecs = append(vecs, is.Bind(reg.Role(RoleKind), reg.KindVec(node.Kind.String())))
	weights = append(weights, 1.0)

	// Name (weight 1.5 — most important for search)
	if node.Name != "" {
		vecs = append(vecs, is.Bind(reg.Role(RoleName), reg.HashVec(node.Name)))
		weights = append(weights, 1.5)
	}

	// Also encode name tokens (split camelCase/snake_case) for partial matching
	for _, tok := range splitNameTokens(node.Name) {
		vecs = append(vecs, is.Bind(reg.Role(RoleName), reg.HashVec(tok)))
		weights = append(weights, 0.5)
	}

	// Parent scope (weight 0.6)
	if node.ParentName != "" {
		vecs = append(vecs, is.Bind(reg.Role(RoleParent), reg.HashVec(node.ParentName)))
		weights = append(weights, 0.6)
	}

	// Language (weight 0.3)
	if node.Language != "" {
		vecs = append(vecs, is.Bind(reg.Role(RoleLang), reg.LangVec(node.Language)))
		weights = append(weights, 0.3)
	}

	if len(vecs) == 0 {
		return &is.Thought{}
	}

	core := is.Superpose(vecs, weights)

	return &is.Thought{
		SourceID:     uint64(node.ID),
		SemanticCore: core,
		Salience:     nodeSalience(node),
		Confidence:   1.0, // parser output is deterministic
	}
}

// BuildCue constructs a partial FHRR cue from a search query string.
// It infers what roles to bind based on query characteristics:
// - PascalCase → likely class/type (bind RoleKind=Class)
// - snake_case or has parens → likely function (bind RoleKind=Function)
// - Each token → bind RoleName
// - Dotted path → bind full name + parent
func BuildCue(query string, reg *Registry) is.ComplexVec {
	var vecs []is.ComplexVec
	var weights []float32

	tokens := queryTokens(query)
	if len(tokens) == 0 {
		return is.ComplexVec{}
	}

	// Detect kind hints
	if looksLikeClass(query) {
		vecs = append(vecs, is.Bind(reg.Role(RoleKind), reg.KindVec("Class")))
		weights = append(weights, 1.0)
	}
	if looksLikeFunction(query) {
		vecs = append(vecs, is.Bind(reg.Role(RoleKind), reg.KindVec("Function")))
		weights = append(weights, 1.0)
	}

	// Dotted path → split into parent + name
	if strings.Contains(query, ".") {
		parts := strings.SplitN(query, ".", 2)
		vecs = append(vecs, is.Bind(reg.Role(RoleParent), reg.HashVec(parts[0])))
		weights = append(weights, 0.8)
		if len(parts) > 1 {
			vecs = append(vecs, is.Bind(reg.Role(RoleName), reg.HashVec(parts[1])))
			weights = append(weights, 1.5)
		}
	}

	// Each token as a name binding
	for _, tok := range tokens {
		vecs = append(vecs, is.Bind(reg.Role(RoleName), reg.HashVec(tok)))
		weights = append(weights, 1.0)
	}

	if len(vecs) == 0 {
		return is.ComplexVec{}
	}

	return is.Superpose(vecs, weights)
}

// nodeSalience assigns importance based on node characteristics.
func nodeSalience(node *graph.Node) float32 {
	switch node.Kind {
	case graph.KindFile:
		return 0.4
	case graph.KindFunction:
		if node.IsTest {
			return 0.5
		}
		name := node.Name
		// Entry points
		if name == "main" || name == "Main" || strings.HasPrefix(name, "Handle") || strings.HasPrefix(name, "Serve") {
			return 1.0
		}
		// Exported
		if len(name) > 0 && unicode.IsUpper(rune(name[0])) {
			return 0.8
		}
		return 0.5
	case graph.KindClass, graph.KindInterface:
		return 0.8
	case graph.KindType:
		return 0.7
	case graph.KindTest:
		return 0.5
	case graph.KindConstant, graph.KindEnum:
		return 0.3
	case graph.KindVariable:
		return 0.2
	default:
		return 0.4
	}
}

// splitNameTokens splits a name by camelCase and snake_case boundaries.
func splitNameTokens(name string) []string {
	if name == "" {
		return nil
	}

	// Split on underscores first
	parts := strings.Split(name, "_")

	var tokens []string
	for _, part := range parts {
		// Split camelCase
		tokens = append(tokens, splitCamelCase(part)...)
	}

	// Only return if we got >1 token (single token = same as the name itself)
	if len(tokens) <= 1 {
		return nil
	}

	// Lowercase all
	for i, t := range tokens {
		tokens[i] = strings.ToLower(t)
	}
	return tokens
}

func splitCamelCase(s string) []string {
	if s == "" {
		return nil
	}
	var tokens []string
	start := 0
	runes := []rune(s)
	for i := 1; i < len(runes); i++ {
		if unicode.IsUpper(runes[i]) && (i+1 >= len(runes) || unicode.IsLower(runes[i+1]) || unicode.IsLower(runes[i-1])) {
			tok := string(runes[start:i])
			if tok != "" {
				tokens = append(tokens, tok)
			}
			start = i
		}
	}
	tok := string(runes[start:])
	if tok != "" {
		tokens = append(tokens, tok)
	}
	return tokens
}

func queryTokens(query string) []string {
	lower := strings.ToLower(query)
	// Split on spaces, dots, underscores
	fields := strings.FieldsFunc(lower, func(r rune) bool {
		return r == ' ' || r == '.' || r == '_' || r == '(' || r == ')'
	})
	var tokens []string
	for _, f := range fields {
		f = strings.TrimSpace(f)
		if f != "" && f != "*" {
			tokens = append(tokens, f)
		}
	}
	return tokens
}

func looksLikeClass(query string) bool {
	// PascalCase: starts with uppercase, has a lowercase after
	if len(query) < 2 {
		return false
	}
	r := []rune(query)
	return unicode.IsUpper(r[0]) && unicode.IsLower(r[1]) && !strings.Contains(query, "_")
}

func looksLikeFunction(query string) bool {
	return strings.Contains(query, "_") || strings.Contains(query, "(") || strings.Contains(query, ")")
}
