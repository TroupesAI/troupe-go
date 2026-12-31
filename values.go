package troupe

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/TroupesAI/troupe-go/internal/macro"
)

// Format 14.
const (
	maxStringValue = 4000
	maxSetMembers  = 256
)

func index(list []string) map[string]int {
	if list == nil {
		return nil
	}
	m := make(map[string]int, len(list))
	for i, s := range list {
		if _, ok := m[s]; !ok {
			m[s] = i
		}
	}
	return m
}

func validValue(v *Variable, values map[string]int, raw jsontext.Value) bool {
	var x any
	if json.Unmarshal(raw, &x) != nil {
		return false
	}
	_, ok := keyValue(v, values, x, true)
	return ok
}

func value(v *Variable, values map[string]int, raw jsontext.Value) (any, bool) {
	return decodeValue(v, values, raw, true)
}

// Recorded writes need only match the current shape and type. Ignore an
// entire map if any one value is incompatible (Format 8.6).
func decodeValue(v *Variable, values map[string]int, raw jsontext.Value, authored bool) (any, bool) {
	var x any
	if json.Unmarshal(raw, &x) != nil {
		return nil, false
	}
	if v.Per != "*" {
		return keyValue(v, values, x, authored)
	}
	m, ok := x.(map[string]any)
	if !ok || len(m) > maxSetMembers {
		return nil, false
	}
	for k, e := range m {
		if k == "" || strings.ContainsAny(k, "\r\n\u2028\u2029") || utf8.RuneCountInString(k) > maxStringValue {
			return nil, false
		}
		m[k], ok = keyValue(v, values, e, authored)
		if !ok {
			return nil, false
		}
	}
	return m, true
}

func keyValue(v *Variable, values map[string]int, x any, authored bool) (any, bool) {
	switch v.Type {
	case "bool":
		b, ok := x.(bool)
		return b, ok
	case "int":
		f, ok := x.(float64)
		if !ok || f != math.Trunc(f) || math.Abs(f) > maxSafeInteger {
			return nil, false
		}
		n := int64(f)
		return n, !authored || n == clamp(v, n)
	case "string", "character", "enum":
		s, ok := x.(string)
		if !ok || utf8.RuneCountInString(s) > maxStringValue {
			return nil, false
		}
		if authored {
			switch v.Type {
			case "character":
				return s, s == "" || macro.IsAuthorID(s) && !slices.Contains(reservedOwnerIDs, s)
			case "enum":
				_, listed := values[s]
				return s, listed
			}
		}
		return s, true
	case "set":
		items, ok := x.([]any)
		if !ok || len(items) > maxSetMembers {
			return nil, false
		}
		members := make([]string, len(items))
		seen := map[string]bool{}
		for i, item := range items {
			s, ok := item.(string)
			_, listed := values[s]
			if !ok || s == "" || utf8.RuneCountInString(s) > maxStringValue || seen[s] || authored && values != nil && !listed {
				return nil, false
			}
			seen[s] = true
			members[i] = s
		}
		return members, true
	}
	return nil, false
}

// zero gives the type default, also used for absent inventory keys (Format 8.1, 8.3).
func zero(v *Variable) any {
	switch v.Type {
	case "bool":
		return false
	case "int":
		return clamp(v, 0)
	case "enum":
		if len(v.Values) > 0 {
			return v.Values[0]
		}
	case "set":
		return []string{}
	}
	return ""
}

func clamp(v *Variable, n int64) int64 {
	if v.Min != nil {
		n = max(n, *v.Min)
	}
	if v.Max != nil {
		n = min(n, *v.Max)
	}
	return n
}
