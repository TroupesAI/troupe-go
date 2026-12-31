package troupe

import (
	"embed"
	"encoding/json/jsontext"
	"errors"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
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

// For a newer minor, ignore only fields unknown to the reader. A field
// of another part variant is still known. Recheck after removal because an
// object such as a story reference can then be empty (Format 13).
func validate(sch *jsonschema.Schema, doc any, newer bool, report func(Code, jsontext.Pointer)) {
	fs := failures(sch, doc)
	if newer {
		for _, f := range fs {
			if props, ok := f.kind.(*kind.AdditionalProperties); ok {
				obj := lookup(doc, f.loc).(map[string]any)
				for _, name := range props.Properties {
					if strings.Contains(f.schemaURL, "/$defs/part/") && (name == "text" || name == "src" || name == "alt") {
						continue
					}
					delete(obj, name)
				}
			}
		}
		if len(fs) > 0 {
			fs = failures(sch, doc)
		}
	}
	for _, f := range fs {
		p := pointer(f.loc)
		if props, ok := f.kind.(*kind.AdditionalProperties); ok {
			for _, name := range props.Properties {
				report(CodeSchema, p.AppendToken(name))
			}
		} else {
			report(CodeSchema, p)
		}
	}
}

// failure is a keyword that fails, at the instance location conformance
// README section 3.4 gives it.
type failure struct {
	kind      jsonschema.ErrorKind
	schemaURL string
	loc       []string
}

// failures returns the independent schema failures (Format 15.3).
func failures(sch *jsonschema.Schema, doc any) []failure {
	err := sch.Validate(doc)
	if err == nil {
		return nil
	}
	var ve *jsonschema.ValidationError
	if !errors.As(err, &ve) {
		panic(err)
	}
	var out []failure
	var walk func(e *jsonschema.ValidationError, parent []string)
	walk = func(e *jsonschema.ValidationError, parent []string) {
		switch k := e.ErrorKind.(type) {
		case *kind.AnyOf, *kind.OneOf:
			// The part's type already chose the media branch. Only src
			// can fail its anyOf, even when another branch rejects type.
			if strings.HasSuffix(e.SchemaURL, "/$defs/part/then") {
				out = append(out, failure{k, e.SchemaURL, append(slices.Clone(e.InstanceLocation), "src")})
				return
			}
			// For a choice between a scalar and a collection, keep every
			// bad item or key. The other branch failing at the collection
			// itself adds no information.
			start := len(out)
			for _, c := range e.Causes {
				walk(c, e.InstanceLocation)
			}
			details := slices.DeleteFunc(out[start:], func(f failure) bool {
				return len(f.loc) == len(e.InstanceLocation)
			})
			if len(details) == 0 {
				out = append(out[:start], failure{k, e.SchemaURL, e.InstanceLocation})
			} else {
				out = out[:start+len(details)]
			}
			return
		case *kind.PropertyNames:
			// v6.0.3 keeps this error's InstanceLocation without copying it,
			// so later validation can overwrite its tokens, though not its
			// length. The object whose names fail is the parent's location
			// or, one deeper, the property whose schema has propertyNames.
			loc := slices.Clone(parent)
			if len(e.InstanceLocation) > len(parent) {
				loc = append(loc, path.Base(path.Dir(e.SchemaURL)))
			}
			// A name that fails is at its property, as a state key in set is
			// (section 3.4).
			out = append(out, failure{k, e.SchemaURL, append(loc, k.Property)})
			return
		}
		if len(e.Causes) == 0 {
			out = append(out, failure{e.ErrorKind, e.SchemaURL, e.InstanceLocation})
		}
		for _, c := range e.Causes {
			walk(c, e.InstanceLocation)
		}
	}
	walk(ve, nil)
	return out
}

// lookup returns the value at loc in doc.
func lookup(doc any, loc []string) any {
	for _, tok := range loc {
		switch v := doc.(type) {
		case map[string]any:
			doc = v[tok]
		case []any:
			i, _ := strconv.Atoi(tok)
			doc = v[i]
		}
	}
	return doc
}

func pointer(loc []string) jsontext.Pointer {
	var p jsontext.Pointer
	for _, tok := range loc {
		p = p.AppendToken(tok)
	}
	return p
}
