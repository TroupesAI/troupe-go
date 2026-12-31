package troupe

import (
	"cmp"
	"encoding/json/jsontext"
	"regexp"
	"slices"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// Format 14. The schemas enforce each field's limits separately.
const (
	maxStorySize    = 32 << 20 // also each line of a session
	maxSessionSize  = 256 << 20
	maxZipEntries   = 10_000
	maxPackedSize   = 544 << 20
	maxUnpackedSize = 512 << 20
	maxCondition    = 4000
	maxText         = 100_000
	maxPartText     = 200_000
)

var packagePath = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]*(/[A-Za-z0-9_-][A-Za-z0-9._-]*)*$`)

func isPackageFile(name string) bool {
	return len(name) <= 255 && packagePath.MatchString(name)
}

// Bound lists before checking or decoding their items, even for editable
// stories whose reports fill before the walk reaches them (Format 14, 15.3).
type scan struct {
	*checker
	doc                           raw
	cuts                          []span
	entries, variables, locations int
}

func (s *scan) lists(schema *jsonschema.Schema, obj raw, p jsontext.Pointer) {
	if schema.Ref != nil {
		schema = schema.Ref
	}
	if schema.If != nil && schema.Then != nil {
		// Both part variants have the same knownBy list.
		schema = schema.Then
	}
	// A shared limit cuts the same owner regardless of JSON member order.
	var worlds, scenarios raw
	for name, value := range obj.members {
		if value.kind() != '[' {
			continue
		}
		switch {
		case p == "" && name == "worlds":
			worlds = value
		case p == "" && name == "scenarios":
			scenarios = value
		default:
			s.field(schema, p, name, value)
		}
	}
	if worlds != nil {
		s.field(schema, p, "worlds", worlds)
	}
	if scenarios != nil {
		s.field(schema, p, "scenarios", scenarios)
	}
}

func (s *scan) field(schema *jsonschema.Schema, p jsontext.Pointer, name string, value raw) {
	field := schema.Properties[name]
	if field == nil {
		return
	}
	if field.Ref != nil {
		field = field.Ref
	}
	if field.Items2020 == nil && name != "knownBy" {
		return
	}
	var total *int
	switch name {
	case "entries":
		total = &s.entries
	case "variables":
		total = &s.variables
	case "locations":
		total = &s.locations
	}
	limit := 1000
	if field.MaxItems != nil {
		limit = *field.MaxItems
	}
	if total != nil {
		limit -= *total
	}
	q := p.AppendToken(name)
	n := s.list(q, value, limit, field.Items2020)
	if total != nil {
		*total += n
	}
}

func (s *scan) list(p jsontext.Pointer, list raw, limit int, items *jsonschema.Schema) int {
	n, end := 0, 1
	for i, item := range list.items {
		if i == limit {
			s.report(CodeSchema, p)
			s.cut(list, end)
			break
		}
		n++
		end = list.end(item)
		if items != nil {
			switch {
			case items.Items2020 != nil:
				s.list(ptr(p, i), item, 1000, nil)
			case item.kind() == '{' && (items.Ref != nil || items.Properties != nil):
				s.lists(items, item, ptr(p, i))
			}
		}
	}
	return n
}

// Keep the closing bracket when dropping a suffix.
func (s *scan) cut(value raw, end int) {
	start := s.doc.start(value)
	s.cuts = append(s.cuts, span{int64(start + end), int64(start + len(value) - 1), nil})
}

func (s *scan) trimmed() raw {
	if len(s.cuts) == 0 {
		return s.doc
	}
	slices.SortFunc(s.cuts, func(a, b span) int { return cmp.Compare(a.start, b.start) })
	out := make(raw, 0, len(s.doc))
	last := int64(0)
	for _, cut := range s.cuts {
		if cut.start >= last {
			out = append(out, s.doc[last:cut.start]...)
			last = cut.end
		}
	}
	s.doc = append(out, s.doc[last:]...)
	s.cuts = nil
	return s.doc
}
