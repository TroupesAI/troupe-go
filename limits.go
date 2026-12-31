package troupe

import (
	"encoding/json/jsontext"
	"iter"
	"maps"
	"regexp"
	"slices"
	"strconv"
)

// Format 14. The schemas enforce each field's limits separately.
const (
	maxStorySize      = 32 << 20 // also each line of a session
	maxSessionSize    = 256 << 20
	maxZipEntries     = 10_000
	maxPackedSize     = 544 << 20
	maxUnpackedSize   = 512 << 20
	maxCondition      = 4000
	maxText           = 100_000
	maxPartText       = 200_000
	maxEntries        = 10_000
	maxVariables      = 1_000
	maxLocations      = 1_000
	maxSessionEntries = 100_000
)

var packagePath = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]*(/[A-Za-z0-9_-][A-Za-z0-9._-]*)*$`)

func isPackageFile(name string) bool {
	return len(name) <= 255 && packagePath.MatchString(name)
}

// scan checks limits shared across owners and lines, and whether media
// paths name package files (Format 12.2, 12.3, 14).
type scan struct {
	report                        func(Code, jsontext.Pointer)
	files                         map[string]bool
	entries, variables, locations int
	trimmed                       bool
}

func (s *scan) story(doc map[string]any) {
	// Package rules take precedence even beyond a collection limit
	// (Format 15.3). Check paths before shortening the lists.
	s.media("", doc, "cover")
	for p, sc := range each(doc, "", "scenarios") {
		for op, o := range each(sc, p, "openings") {
			s.partPaths(op, o)
		}
	}
	s.lists("", doc, 1000, "tags", "authors", "warnings")
	s.lists("", doc, 100, "scenarios")
	s.header(doc)
	for p, sc := range each(doc, "", "scenarios") {
		s.owner(p, sc)
		s.lists(p, sc, 100, "openings")
		s.lists(p, sc, 1000, "cast", "worlds")
		for op, o := range each(sc, p, "openings") {
			s.content(op, o)
			s.set(op, o)
		}
	}
}

func (s *scan) header(doc map[string]any) {
	for p, c := range each(doc, "", "characters") {
		s.media(p, c, "avatar")
		for ip, image := range each(c, p, "images") {
			s.media(ip, image, "src")
		}
	}
	for p, w := range each(doc, "", "worlds") {
		for lp, l := range each(w, p, "locations") {
			s.media(lp, l, "image")
		}
	}
	s.lists("", doc, 256, "characters", "worlds")
	for p, c := range each(doc, "", "characters") {
		s.lists(p, c, 1000, "images", "aliases", "examples")
		if examples, ok := c["examples"].([]any); ok {
			for i, exchange := range examples {
				if lines, _ := exchange.([]any); len(lines) > 1000 {
					s.report(CodeSchema, ptr(p, "examples", i))
					examples[i] = lines[:1000]
					s.trimmed = true
				}
			}
		}
		for ip, image := range each(c, p, "images") {
			s.lists(ip, image, 1000, "tags")
		}
		s.owner(p, c)
	}
	for p, w := range each(doc, "", "worlds") {
		s.count(p, w, "locations", &s.locations, maxLocations)
		s.owner(p, w)
	}
}

func (s *scan) message(doc map[string]any) {
	s.partPaths("", doc)
	s.content("", doc)
	s.set("", doc)
	s.lists("", doc, 1000, "drop")
	s.entryLists("", doc, maxSessionEntries)
}

func (s *scan) owner(p jsontext.Pointer, o map[string]any) {
	s.entryLists(p, o, maxEntries)
	s.count(p, o, "variables", &s.variables, maxVariables)
	for q, v := range each(o, p, "variables") {
		s.lists(q, v, 1000, "values", "by")
		s.value(q, v, "initial")
		if m, ok := v["initialFor"].(map[string]any); ok {
			for _, k := range slices.Sorted(maps.Keys(m)) {
				s.value(q.AppendToken("initialFor"), m, k)
			}
		}
	}
}

func (s *scan) entryLists(p jsontext.Pointer, o map[string]any, limit int) {
	s.count(p, o, "entries", &s.entries, limit)
	for q, e := range each(o, p, "entries") {
		s.lists(q, e, 1000, "keywords", "knownBy")
	}
}

func (s *scan) set(p jsontext.Pointer, o map[string]any) {
	set, _ := o["set"].(map[string]any)
	for _, k := range slices.Sorted(maps.Keys(set)) {
		if k == "scene.present" || k == "scene.players" {
			s.lists(p.AppendToken("set"), set, 1000, k)
		} else {
			s.value(p.AppendToken("set"), set, k)
		}
	}
}

func (s *scan) value(p jsontext.Pointer, o map[string]any, key string) {
	// State keys and initialFor IDs are ASCII (Format 2.3, 8.5).
	// Bound the prefix before copying it into each member's pointer.
	if len(key) > 1000 {
		s.report(CodeSchema, p.AppendToken(key))
		delete(o, key)
		s.trimmed = true
		return
	}
	m, ok := o[key].(map[string]any)
	if !ok {
		s.lists(p, o, maxSetMembers, key)
		return
	}
	if len(m) > maxSetMembers {
		s.report(CodeSchema, p.AppendToken(key))
		delete(o, key)
		s.trimmed = true
		return
	}
	p = p.AppendToken(key)
	for _, name := range slices.Sorted(maps.Keys(m)) {
		s.lists(p, m, maxSetMembers, name)
	}
}

// The schema validator checks every item even past maxItems. Keep only
// the bounded prefix for it and the remaining checks (Format 14).
func (s *scan) lists(p jsontext.Pointer, o map[string]any, limit int, keys ...string) {
	for _, k := range keys {
		if values, _ := o[k].([]any); len(values) > limit {
			s.report(CodeSchema, p.AppendToken(k))
			o[k] = values[:limit]
			s.trimmed = true
		}
	}
}

func (s *scan) count(p jsontext.Pointer, o map[string]any, key string, total *int, limit int) {
	values, _ := o[key].([]any)
	s.lists(p, o, max(limit-*total, 0), key)
	*total += len(values)
}

func (s *scan) content(p jsontext.Pointer, o map[string]any) {
	s.lists(p, o, 1000, "content")
	for pp, part := range each(o, p, "content") {
		s.lists(pp, part, 1000, "knownBy")
	}
}

func (s *scan) partPaths(p jsontext.Pointer, o map[string]any) {
	for pp, part := range each(o, p, "content") {
		switch part["type"] {
		case "image", "audio", "video":
			s.media(pp, part, "src")
		}
	}
}

func (s *scan) media(p jsontext.Pointer, o map[string]any, key string) {
	if path, _ := o[key].(string); isPackageFile(path) && !s.files[path] {
		s.report(CodeUnreadable, p.AppendToken(key))
	}
}

// each yields objects with the indices they have before decoding, even when
// an item of the wrong type makes the whole list fail the schema.
func each(o map[string]any, p jsontext.Pointer, key string) iter.Seq2[jsontext.Pointer, map[string]any] {
	return func(yield func(jsontext.Pointer, map[string]any) bool) {
		items, _ := o[key].([]any)
		for i, item := range items {
			obj, ok := item.(map[string]any)
			if ok && !yield(p.AppendToken(key).AppendToken(strconv.Itoa(i)), obj) {
				return
			}
		}
	}
}
