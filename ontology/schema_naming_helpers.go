package ontology

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// @INFO: PostgreSQL silently truncates identifiers after 63 bytes (MySQL rejects > 64).
const maxIdentifierLength = 63

var (
	nonIdentifier = regexp.MustCompile(`[^a-zA-Z0-9_]+`)
	acronymBorder = regexp.MustCompile(`([A-Z]+)([A-Z][a-z])`)
	wordBorder    = regexp.MustCompile(`([a-z0-9])([A-Z])`)
)

func CapitalizeWordsManual(input string) string {
	words := strings.Fields(input) // @INFO: Splits by whitespace
	for i, word := range words {
		if word == "" {
			continue
		}
		// @HINT: Decode the first rune (safely handle Unicode characters)
		r, size := utf8.DecodeRuneInString(word)
		if r == utf8.RuneError {
			continue
		}
		// @HINT: Capitalize the first rune and append the rest of the word
		words[i] = string(unicode.ToUpper(r)) + word[size:]
	}
	return strings.Join(words, " ")
}

// @HINT: "FleetManager" -> "fleet_manager", "HTTPServer" -> "http_server".
func NormalizeIdentifier(value string) string {
	value = strings.TrimSpace(value)
	value = acronymBorder.ReplaceAllString(value, "${1}_${2}")
	value = wordBorder.ReplaceAllString(value, "${1}_${2}")
	value = strings.ToLower(value)
	value = nonIdentifier.ReplaceAllString(value, "_")
	value = strings.Trim(value, "_")

	if value == "" {
		return "unnamed"
	}

	return LimitIdentifier(value)
}

// @HINT: Shortens long identifiers with a stable hash so two of them never collide.
func LimitIdentifier(value string) string {
	if len(value) <= maxIdentifierLength {
		return value
	}
	sum := sha256.Sum256([]byte(value))
	suffix := "_" + hex.EncodeToString(sum[:4])
	return value[:maxIdentifierLength-len(suffix)] + suffix
}

// @HINT: Joins parts into one identifier, e.g. ("ck", "trip", "status").
func JoinIdentifier(parts ...string) string {
	normalized := make([]string, 0, len(parts))
	for _, part := range parts {
		normalized = append(normalized, NormalizeIdentifier(part))
	}
	return LimitIdentifier(strings.Join(normalized, "_"))
}

func JunctionTableName(
	source string,
	relationship Relationship,
	index int,
) string {
	name := JoinIdentifier(source, relationship.Name, relationship.Target)
	if index <= 1 {
		return name
	}
	return LimitIdentifier(fmt.Sprintf("%s_%d", name, index))
}

func SortedKeys[T any](m map[string]T) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// @HINT: Reserves `name` in `used`; adds a numeric suffix when it is taken.
func uniqueName(used map[string]bool, name string) string {
	candidate := name
	for i := 2; used[candidate]; i++ {
		candidate = LimitIdentifier(fmt.Sprintf("%s_%d", name, i))
	}
	used[candidate] = true
	return candidate
}

// @HINT: Best candidate for a misspelt name, or "" when nothing is close.
func closestName(name string, candidates []string) string {
	best, bestDistance := "", len(name)/3+min(len(name)/2, 2)
	for _, candidate := range candidates {
		d := editDistance(strings.ToLower(name), strings.ToLower(candidate))
		if d < bestDistance {
			best, bestDistance = candidate, d
		}
	}
	return best
}

func didYouMean(name string, candidates []string) string {
	if best := closestName(name, candidates); best != "" {
		return fmt.Sprintf("; did you mean '%s'?", best)
	}
	return ""
}

func editDistance(a, b string) int {
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := 1; i <= len(a); i++ {
		previous := row[0]
		row[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			current := min(row[j]+1, row[j-1]+1, previous+cost)
			previous, row[j] = row[j], current
		}
	}
	return row[len(b)]
}
