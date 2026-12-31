package troupe

import (
	"embed"
	"encoding/json/jsontext"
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
	stateValue             *jsonschema.Schema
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
		story:      c.MustCompile(ids["story"]),
		header:     c.MustCompile(ids["session-header"]),
		message:    c.MustCompile(ids["message"]),
		stateValue: c.MustCompile(ids["story"] + "#/$defs/stateValue"),
		media:      map[string]*jsonschema.Schema{},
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
	*scan
}

func (v validation) fail(loc []string) bool {
	v.report(CodeSchema, pointer(loc))
	return !v.full
}

// walk stops and returns false as soon as the report fills.
func (v validation) walk(s *jsonschema.Schema, x raw, loc []string) bool {
	kind := x.kind()
	if kind != '{' && kind != '[' {
		return s.Validate(x.scalar()) == nil || v.fail(loc)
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
		if matches(s.If, x) {
			branch = s.Then
		}
		if branch != nil && !v.walk(branch, x, loc) {
			return false
		}
	}
	var shape any
	var ok bool
	if kind == '[' {
		shape, ok = v.array(s, x, loc)
	} else {
		shape, ok = v.object(s, x, loc)
	}
	if !ok {
		return false
	}
	// An opening restricts names alongside $ref. Reject them before the
	// referenced schema descends into their values (Format 15.3).
	if s.Ref != nil && !v.walk(s.Ref, x, loc) {
		return false
	}
	return alone(s).Validate(shape) == nil || v.fail(loc)
}

func (v validation) array(s *jsonschema.Schema, x raw, loc []string) ([]any, bool) {
	var items []any
	if s.Items2020 != nil {
		end := 1
		for i, item := range x.items {
			if s.MaxItems != nil && i == *s.MaxItems {
				v.cut(x, end)
				if !v.fail(loc) {
					return nil, false
				}
				break
			}
			end = x.end(item)
			if !v.walk(s.Items2020, item, append(loc, strconv.Itoa(i))) {
				return nil, false
			}
			if s.UniqueItems {
				items = append(items, comparableItem(item))
			} else {
				items = append(items, nil)
			}
		}
	}
	return items, true
}

func (v validation) object(s *jsonschema.Schema, x raw, loc []string) (map[string]any, bool) {
	obj := map[string]any{}
	if s.Properties != nil || s.PropertyNames != nil || s.AdditionalProperties != nil || s.DependentSchemas != nil ||
		len(s.Required) > 0 || s.Not != nil {
		for name, child := range x.members {
			if s.AdditionalProperties == false && s.Properties[name] == nil {
				// A field of another part variant is still known (Format 13).
				variant := strings.Contains(s.Location, "/$defs/part/") && (name == "text" || name == "src" || name == "alt")
				if v.newer && !variant {
					continue
				}
				if !v.fail(append(loc, name)) {
					return nil, false
				}
			}
			// Only presence and size matter to the object's own assertions.
			// A map such as labels can hold millions of names.
			if testsPresence(s, name) ||
				s.MinProperties != nil && len(obj) < *s.MinProperties || s.MaxProperties != nil {
				obj[name] = nil
			}
			if !v.member(s, x, name, child, loc) {
				return nil, false
			}
		}
	}
	return obj, true
}

func testsPresence(s *jsonschema.Schema, name string) bool {
	return slices.Contains(s.Required, name) || s.Not != nil && slices.Contains(s.Not.Required, name)
}

// matches evaluates an if or a non-recursive anyOf branch. They inspect
// only the presence of named fields and their scalar values.
func matches(s *jsonschema.Schema, x raw) bool {
	if x.kind() == '[' {
		return s.Validate([]any{}) == nil
	}
	obj := map[string]any{}
	for name, child := range x.members {
		if s.Properties[name] != nil || testsPresence(s, name) {
			obj[name] = child.scalar()
		}
	}
	return s.Validate(obj) == nil
}

// All unique lists hold scalars. Compare malformed collection items too,
// without unpacking a tree for them or conflating them with JSON strings.
func comparableItem(item raw) any {
	if k := item.kind(); k == '{' || k == '[' {
		value := jsontext.Value(item).Clone()
		_ = value.Canonicalize(jsontext.AllowDuplicateNames(true))
		return []any{string(value)}
	}
	return item.scalar()
}

func (v validation) member(s *jsonschema.Schema, obj raw, name string, child raw, loc []string) bool {
	if dependent := s.DependentSchemas[name]; dependent != nil && !v.walk(dependent, obj, loc) {
		return false
	}
	if s.PropertyNames != nil {
		if len(v.failures) != 0 && v.badName(pointer(append(loc, name))) {
			return true
		}
		if s.PropertyNames.Validate(name) != nil {
			v.record(CodeSchema, pointer(append(loc, name)), true)
			return !v.full
		}
	}
	property := s.Properties[name]
	if property == nil {
		property, _ = s.AdditionalProperties.(*jsonschema.Schema)
	}
	if property == nil {
		return true
	}
	// Bound state collections only after their names pass. Even a limit
	// failure below a bad name would repeat it in a child pointer.
	if child.kind() == '{' && property.Ref == schemas().stateValue {
		count := 0
		for range child.members {
			if count++; count > maxSetMembers {
				v.cut(child, 1)
				return v.fail(append(loc, name))
			}
		}
	}
	return v.walk(property, child, append(loc, name))
}

func (v validation) anyOf(s *jsonschema.Schema, x raw, loc []string) bool {
	// Only one branch can accept a collection in stateValue, keyValue
	// and knownBy. Walk it directly so both the collection and its items
	// can fail, and the report bounds the work even in nested inventories.
	list := x.kind() == '['
	for _, branch := range s.AnyOf {
		if list && (branch.Items2020 != nil || branch.Ref != nil && len(branch.Ref.AnyOf) > 0) ||
			!list && branch.AdditionalProperties != nil {
			return v.walk(branch, x, loc)
		}
	}
	for _, branch := range s.AnyOf {
		if matches(branch, x) {
			return true
		}
	}
	// The part's type already chose the media branch. Only src can fail.
	if strings.HasSuffix(s.Location, "/$defs/part/then") {
		return v.fail(append(loc, "src"))
	}
	return v.fail(loc)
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
