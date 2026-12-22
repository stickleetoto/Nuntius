package service

import (
	"crypto/rand"
	"encoding/hex"
	"regexp"
	"slices"
)

const (
	NodeIDPrefix        = "node"
	ObservationIDPrefix = "obs"
	ComparisonIDPrefix  = "cmp"
)

var idPattern = regexp.MustCompile(`^(node|obs|cmp|trace|msr)-[0-9a-f]{32}$`)

// NewID returns a random 128-bit ID. It is unrelated to any device property.
func NewID(prefix string) string {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic("nuntius: system random source failed: " + err.Error())
	}
	return prefix + "-" + hex.EncodeToString(raw[:])
}

func ValidID(prefix, id string) bool {
	return idPattern.MatchString(id) && id[:len(prefix)+1] == prefix+"-"
}

// ShortID is only for display and default aliases. It is never accepted as an ID.
func ShortID(id string) string {
	if len(id) < 8 {
		return id
	}
	for i := range id {
		if id[i] == '-' && len(id) >= i+9 {
			return id[i+1 : i+9]
		}
	}
	return id[:8]
}

func sortedKeys[M ~map[string]V, V any](m M) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}
