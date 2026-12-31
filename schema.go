package troupe

import (
	"embed"
	"encoding/json/jsontext"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

//go:embed spec/schemas/*.json
var schemaFiles embed.FS

// Go's regexp takes over a second to check a 32 MiB data URI. The
// schemas split the alphabet and length into two patterns. Use the schema's
// own media type prefix, checking only the base64 payload directly.
type base64Pattern struct {
	pattern string
	prefix  *regexp.Regexp
}

func (p base64Pattern) String() string { return p.pattern }

func (p base64Pattern) MatchString(s string) bool {
	if p.prefix == nil {
		_, payload, _ := strings.Cut(s, ",")
		return len(payload) > 0 && len(payload)%4 == 0
	}
	prefix := p.prefix.FindString(s)
	if prefix == "" {
		return false
	}
	data := strings.TrimSuffix(strings.TrimSuffix(s[len(prefix):], "="), "=")
	return len(data) > 0 && strings.TrimLeft(data, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/") == ""
}

type schemaSet struct {
	story, header, message *jsonschema.Schema
	media                  map[string]*jsonschema.Schema
}

// schemas compiles the embedded schemas on first use. Each is registered under
// its $id, so references between them never reach the network.
var schemas = sync.OnceValue(func() schemaSet {
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	c.UseRegexpEngine(func(p string) (jsonschema.Regexp, error) {
		if p == `^[^,]*,(?:....)+$` {
			return base64Pattern{pattern: p}, nil
		}
		if before, ok := strings.CutSuffix(p, `[A-Za-z0-9+/]+={0,2}$`); ok {
			return base64Pattern{pattern: p, prefix: regexp.MustCompile(before)}, nil
		}
		return regexp.Compile(p)
	})
	ids := map[string]string{}
	for _, name := range []string{"story", "session-header", "message"} {
		f, err := schemaFiles.Open("spec/schemas/" + name + ".schema.json")
		if err != nil {
			panic(err)
		}
		doc, err := jsonschema.UnmarshalJSON(f)
		if err != nil {
			panic(err)
		}
		ids[name] = doc.(map[string]any)["$id"].(string)
		if err := c.AddResource(ids[name], doc); err != nil {
			panic(err)
		}
	}
	set := schemaSet{
		story:   c.MustCompile(ids["story"]),
		header:  c.MustCompile(ids["session-header"]),
		message: c.MustCompile(ids["message"]),
		media:   map[string]*jsonschema.Schema{},
	}
	for _, media := range []string{"image", "audio", "video"} {
		set.media[media] = c.MustCompile(ids["story"] + "#/$defs/" + media)
	}
	return set
})

// validation finds where a document breaks its schema, and can stop early.
// The library can't, and its errors for a whole document can take a thousand
// times the document's memory, so walk goes from value to value and has the
// library judge each list or object without what it holds.
type validation struct {
	newer bool // the document is of a newer minor
	fail  func(loc []string) bool
}

// walk passes fail the location of each failure in x, which is at loc. Once
// fail returns false, walk stops and returns false. Locations are those of
// conformance README section 3.4, and fail must copy one to keep it.
func (v validation) walk(s *jsonschema.Schema, x any, loc []string) bool {
	switch x.(type) {
	case []any, map[string]any:
	default:
		return s.Validate(x) == nil || v.fail(loc)
	}
	if s.Ref != nil && !v.walk(s.Ref, x, loc) {
		return false
	}
	for _, all := range s.AllOf {
		if !v.walk(all, x, loc) {
			return false
		}
	}
	if len(s.AnyOf) > 0 && !v.anyOf(s, x, loc) {
		return false
	}
	if s.If != nil {
		branch := s.Else
		if s.If.Validate(x) == nil {
			branch = s.Then
		}
		if branch != nil && !v.walk(branch, x, loc) {
			return false
		}
	}
	switch x := x.(type) {
	case []any:
		if s.Items2020 == nil {
			break
		}
		for i, item := range x {
			if !v.walk(s.Items2020, item, append(loc, strconv.Itoa(i))) {
				return false
			}
		}
	case map[string]any:
		// Sorting takes time, and many schemas say nothing about members.
		if s.Properties == nil && s.PropertyNames == nil && s.AdditionalProperties == nil && s.DependentSchemas == nil {
			break
		}
		for _, name := range slices.Sorted(maps.Keys(x)) {
			if !v.member(s, x, name, loc) {
				return false
			}
		}
	}
	// Judge an object once member has removed what a newer minor adds, since
	// one such as a story reference can then be empty (Format 13).
	return alone(s).Validate(x) == nil || v.fail(loc)
}

func (v validation) member(s *jsonschema.Schema, obj map[string]any, name string, loc []string) bool {
	if dependent := s.DependentSchemas[name]; dependent != nil && !v.walk(dependent, obj, loc) {
		return false
	}
	if s.PropertyNames != nil && s.PropertyNames.Validate(name) != nil && !v.fail(append(loc, name)) {
		return false
	}
	property := s.Properties[name]
	if property == nil && s.AdditionalProperties == false {
		// For a newer minor, ignore only fields unknown to the reader. A field
		// of another part variant is still known (Format 13).
		variant := strings.Contains(s.Location, "/$defs/part/") && (name == "text" || name == "src" || name == "alt")
		if !v.newer || variant {
			return v.fail(append(loc, name))
		}
		delete(obj, name)
		return true
	}
	if property == nil {
		property, _ = s.AdditionalProperties.(*jsonschema.Schema)
	}
	return property == nil || v.walk(property, obj[name], append(loc, name))
}

func (v validation) anyOf(s *jsonschema.Schema, x any, loc []string) bool {
	// For a choice between a scalar and a collection, keep every bad item or
	// key. The other branch failing at the collection itself adds no
	// information.
	var inside [][]string
	for _, branch := range s.AnyOf {
		matches := true
		validation{v.newer, func(at []string) bool {
			matches = false
			if len(at) > len(loc) {
				inside = append(inside, slices.Clone(at))
			}
			return true
		}}.walk(branch, x, loc)
		if matches {
			return true
		}
	}
	// The part's type already chose the media branch. Only src can fail its
	// anyOf, even when another branch rejects type.
	if strings.HasSuffix(s.Location, "/$defs/part/then") {
		return v.fail(append(loc, "src"))
	}
	for _, at := range inside {
		if !v.fail(at) {
			return false
		}
	}
	return len(inside) > 0 || v.fail(loc)
}

var alones sync.Map

// alone returns s without the keywords walk applies. The library applies every
// other one, but walk must apply any that depends on those, such as
// patternProperties.
func alone(s *jsonschema.Schema) *jsonschema.Schema {
	if a, ok := alones.Load(s); ok {
		return a.(*jsonschema.Schema)
	}
	a := *s
	a.Ref, a.AllOf, a.AnyOf = nil, nil, nil
	a.If, a.Then, a.Else = nil, nil, nil
	a.Items2020 = nil
	a.PropertyNames, a.DependentSchemas = nil, nil
	a.Properties, a.AdditionalProperties = nil, nil
	alones.Store(s, &a)
	return &a
}

func pointer(loc []string) jsontext.Pointer {
	var p jsontext.Pointer
	for _, tok := range loc {
		p = p.AppendToken(tok)
	}
	return p
}
