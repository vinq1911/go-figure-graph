package field

import (
	"hash/fnv"
	"math/rand"
	"sync"

	is "github.com/vinq1911/insanesearch"
)

// Role IDs for code entity encoding. Each role gets a unique random
// hypervector via the SymbolRegistry; fillers are deterministic
// hash-derived vectors from the actual string values.
const (
	RoleFile   uint32 = 1
	RoleKind   uint32 = 2
	RoleName   uint32 = 3
	RoleParent uint32 = 4
	RoleLang   uint32 = 5
)

// Registry manages symbol vectors for FHRR role-filler encoding.
// Role vectors come from InsaneSearch's SymbolRegistry (random, fixed per ID).
// Filler vectors are deterministically derived from string hashes.
type Registry struct {
	sym *is.SymbolRegistry

	mu       sync.RWMutex
	strCache map[string]is.ComplexVec // string -> deterministic vector cache
}

// NewRegistry creates a registry with the given random seed.
// The seed must be consistent across sessions for the same graph
// to produce identical encodings.
func NewRegistry(seed int64) *Registry {
	return &Registry{
		sym:      is.NewSymbolRegistry(seed),
		strCache: make(map[string]is.ComplexVec),
	}
}

// Role returns the hypervector for a role ID.
func (r *Registry) Role(id uint32) is.ComplexVec {
	return r.sym.Get(id)
}

// HashVec returns a deterministic hypervector for a string.
// The same string always produces the same vector (via FNV hash → seeded RNG).
// Results are cached.
func (r *Registry) HashVec(s string) is.ComplexVec {
	if s == "" {
		return is.ComplexVec{}
	}

	r.mu.RLock()
	if v, ok := r.strCache[s]; ok {
		r.mu.RUnlock()
		return v
	}
	r.mu.RUnlock()

	// Deterministic: FNV hash of string seeds the RNG
	h := fnv.New64a()
	h.Write([]byte(s))
	rng := rand.New(rand.NewSource(int64(h.Sum64())))
	v := is.RandomVec(rng)

	r.mu.Lock()
	r.strCache[s] = v
	r.mu.Unlock()

	return v
}

// KindVec returns a cached vector for a node kind string.
// Convenience wrapper around HashVec with a "kind:" prefix to avoid
// collisions with other string domains.
func (r *Registry) KindVec(kind string) is.ComplexVec {
	return r.HashVec("kind:" + kind)
}

// LangVec returns a cached vector for a programming language.
func (r *Registry) LangVec(lang string) is.ComplexVec {
	return r.HashVec("lang:" + lang)
}
