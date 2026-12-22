// Package remotemcp holds finished parts of the remote MCP endpoint of a hub.
// The endpoint itself does not exist yet and nothing imports this package. See
// docs/development/preserved/v1.5-remote-mcp.md.
package remotemcp

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Stored text may reach a client in one of three ways: as an ID with a fixed
// form, as a word from a fixed list, or as a label. Notes, account names and
// error text get no field in an output struct.

const (
	// withheld replaces a label that looks like private data.
	withheld      = "(withheld)"
	other         = "other"
	maxLabelRunes = 64
)

var (
	idPattern = regexp.MustCompile(`^(node|obs|msr|inc)-[0-9a-f]{32}$`)

	private = regexp.MustCompile(`(?i)[0-9]{1,3}(\.[0-9]{1,3}){3}` + // IPv4 address
		`|[0-9a-f]{2}([-. ][0-9a-f]{2}){5}|[0-9a-f]{4}\.[0-9a-f]{4}\.[0-9a-f]{4}` + // hardware address
		`|[0-9a-f]{12}` + // hardware address or part of a key
		`|nmcp_|nuntius1\.`) // Nuntius secrets
)

// id returns "" for anything that is not a Nuntius ID.
func id(text string) string {
	if idPattern.MatchString(text) {
		return text
	}
	return ""
}

// label passes names that people chose for devices, groups, targets and rules.
// The characters exclude IPv6 addresses, paths, URLs and most text that could
// pose as an instruction to the model.
func label(text string) string {
	forbidden := func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsMark(r) && !unicode.IsDigit(r) && !strings.ContainsRune(" ._-()", r)
	}
	if !utf8.ValidString(text) || utf8.RuneCountInString(text) > maxLabelRunes || private.MatchString(text) || strings.ContainsFunc(text, forbidden) {
		return withheld
	}
	return text
}

// word returns the text if it is in the list and "other" if not.
func word[T ~string](text T, list ...T) string {
	if text == "" || slices.Contains(list, text) {
		return string(text)
	}
	return other
}

// failures keeps the known codes. Unknown ones are added up as "other".
func failures(counts map[string]int) map[string]int {
	out := map[string]int{}
	for code, n := range counts {
		out[word(code, "timeout", "refused", "unreachable", "no_reply", "cancelled", "time_limit", "probe_failed",
			"nxdomain", "servfail", "malformed", "empty", "name_not_resolved")] += n
	}
	return out
}
