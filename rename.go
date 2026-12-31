package troupe

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/TroupesAI/troupe-go/internal/condition"
	"github.com/TroupesAI/troupe-go/internal/macro"
)

// RenameID returns a JSON Patch (RFC 6902) giving the object at the JSON
// Pointer object a new ID and rewriting its references in the story. The
// object is an item of a list CheckID accepts, including an explicit seat.
// A renamed map member moves to the end.
//
// The second result lists pointers to references left for the author:
// shared IDs (including a seat shared by scenarios), conflicting map keys,
// ambiguous opening IDs and unparseable expressions containing the ID.
// A character value or cast key is a reference. Other strings and inventory
// keys are literal (Format 8.3, 9). Opaque data and sessions are untouched.
//
// Renaming to the same ID gives an empty patch. An error wraps ErrBadPointer,
// ErrIDInvalid or ErrIDTaken as for CheckID.
func (st *Story) RenameID(object, id string) (jsontext.Value, []string, error) {
	p := jsontext.Pointer(object)
	sc, ok := st.idScope(p.Parent())
	i, isIndex := arrayIndex(p.LastToken())
	if !p.IsValid() || !ok || !isIndex || i >= len(sc.objects) || sc.kind == "seat" && *sc.ids[i] == "" {
		return nil, nil, fmt.Errorf("troupe: %w: %q names no object with an ID", ErrBadPointer, object)
	}
	old := *sc.ids[i]
	if id == old {
		return jsontext.Value("[]"), nil, nil
	}
	if err := sc.check(id); err != nil {
		return nil, nil, err
	}
	shared := old != "" && len(sc.taken[old]) > 1
	field := "id"
	if sc.kind == "seat" {
		field = "seat"
		for j, s := range st.Scenarios {
			if s.Cast == nil && old == "you" {
				shared = true
			}
			if p.Parent() == ptr("", "scenarios", j, "cast") {
				continue
			}
			if slices.ContainsFunc(s.Cast, func(m CastMember) bool { return m.Seat == old }) {
				shared = true
			}
		}
	}
	if shared {
		// The others' IDs read as absent in a copy, whose JSON Pointers are
		// the story's, so the references are found as if the object alone
		// had the ID.
		st = st.clone()
		sc, _ = st.idScope(p.Parent())
		for _, s := range sc.taken[old] {
			if s != sc.ids[i] {
				*s = ""
			}
		}
	}
	r := &renamer{
		names: newNames(st, nil), target: sc.objects[i],
		old: old, id: id, scenarios: st.Scenarios,
		word: regexp.MustCompile(`\b` + regexp.QuoteMeta(old) + `\b`),
	}
	r.ops = append(r.ops, operation{Op: "add", Path: string(ptr(p, field)), Value: quote(id)})
	if old != "" {
		r.story(st)
	}
	if shared {
		for _, op := range r.ops[1:] {
			r.leave(jsontext.Pointer(cmp.Or(op.From, op.Path)))
		}
		r.ops = r.ops[:1]
	}
	patch, err := json.Marshal(r.ops)
	if err != nil {
		panic(err) // the operations are JSON
	}
	return patch, r.left, nil
}

// clone returns a copy of st whose objects with IDs are its own.
func (st *Story) clone() *Story {
	c := *st
	c.Characters = slices.Clone(st.Characters)
	for i := range c.Characters {
		ch := &c.Characters[i]
		ch.Entries, ch.Variables = slices.Clone(ch.Entries), slices.Clone(ch.Variables)
	}
	c.Worlds = slices.Clone(st.Worlds)
	for i := range c.Worlds {
		w := &c.Worlds[i]
		w.Locations, w.Entries, w.Variables = slices.Clone(w.Locations), slices.Clone(w.Entries), slices.Clone(w.Variables)
	}
	c.Scenarios = slices.Clone(st.Scenarios)
	for i := range c.Scenarios {
		s := &c.Scenarios[i]
		s.Cast = slices.Clone(s.Cast)
		s.Openings, s.Entries, s.Variables = slices.Clone(s.Openings), slices.Clone(s.Entries), slices.Clone(s.Variables)
	}
	return &c
}

// operation is an operation of a JSON Patch (RFC 6902).
type operation struct {
	Op    string         `json:"op"`
	From  string         `json:"from,omitempty"`
	Path  string         `json:"path"`
	Value jsontext.Value `json:"value,omitzero"`
}

// renamer finds the references to an object being renamed.
type renamer struct {
	names     *names
	target    any // the object
	old, id   string
	word      *regexp.Regexp // the old ID as a word
	scenarios []Scenario
	ops       []operation
	left      []string
}

// targets reports whether the object being renamed is a T.
func targets[T any](r *renamer) bool {
	_, ok := r.target.(*T)
	return ok
}

func (r *renamer) person() bool { return targets[Character](r) || targets[CastMember](r) }

func (r *renamer) story(st *Story) {
	for i := range st.Characters {
		c, p := &st.Characters[i], ptr("", "characters", i)
		r.text(ptr(p, "description"), c.Description, nil, c.own())
		r.text(ptr(p, "summary"), c.Summary, nil, c.own())
		for j, exchange := range c.Examples {
			for k, l := range exchange {
				r.character(ptr(p, "examples", j, k, "speaker"), l.Speaker)
				r.text(ptr(p, "examples", j, k, "text"), l.Text, nil, c.own())
			}
		}
		r.owner(p, c.Entries, nil, c.own())
	}
	for i := range st.Worlds {
		w, p := &st.Worlds[i], ptr("", "worlds", i)
		r.text(ptr(p, "description"), w.Description, nil, w.own())
		for j, l := range w.Locations {
			r.location(ptr(p, "locations", j, "parent"), l.Parent)
			r.text(ptr(p, "locations", j, "description"), l.Description, nil, w.own())
		}
		r.owner(p, w.Entries, nil, w.own())
	}
	for i := range st.Scenarios {
		s, p := &st.Scenarios[i], ptr("", "scenarios", i)
		r.text(ptr(p, "premise"), s.Premise, s, s.own())
		r.text(ptr(p, "briefing"), s.Briefing, s, s.own())
		for j, m := range s.Cast {
			if targets[Character](r) {
				r.character(ptr(p, "cast", j, "character"), m.Character)
			}
			r.text(ptr(p, "cast", j, "notes"), m.Notes, s, s.own())
		}
		if s.Worlds != nil {
			for j, w := range *s.Worlds {
				r.world(ptr(p, "worlds", j), w)
			}
		}
		for j, o := range s.Openings {
			r.set(ptr(p, "openings", j, "set"), s, o.Set)
			for k, part := range o.Content {
				pp := ptr(p, "openings", j, "content", k)
				r.character(ptr(pp, "speaker"), part.Speaker)
				r.characters(ptr(pp, "knownBy"), part.KnownBy)
				r.text(ptr(pp, "text"), part.Text, s, s.own())
				r.text(ptr(pp, "alt"), part.Alt, s, s.own())
			}
		}
		r.owner(p, s.Entries, s, s.own())
	}
}

func (r *renamer) owner(p jsontext.Pointer, entries []Entry, s *Scenario, own ownVars) {
	for i, e := range entries {
		q := ptr(p, "entries", i)
		r.characters(ptr(q, "knownBy"), e.KnownBy)
		r.text(ptr(q, "text"), e.Text, s, own)
		r.condition(ptr(q, "when"), e.When, s, own)
	}
	for i, v := range own.list() {
		q := ptr(p, "variables", i)
		r.text(ptr(q, "description"), v.Description, s, own)
		if !r.person() {
			continue
		}
		if v.Type == "character" {
			r.value(ptr(q, "initial"), v.Initial)
			if _, ok := v.Labels[r.old]; ok {
				_, clash := v.Labels[r.id]
				r.move(ptr(q, "labels"), r.old, r.id, clash)
			}
			for _, k := range slices.Sorted(maps.Keys(v.InitialFor)) {
				r.value(ptr(q, "initialFor", k), v.InitialFor[k])
			}
		}
		if _, ok := v.InitialFor[r.old]; ok {
			_, clash := v.InitialFor[r.id]
			r.move(ptr(q, "initialFor"), r.old, r.id, clash)
		}
	}
}

// A character value may itself be in an inventory. Only its value is an ID.
func (r *renamer) value(p jsontext.Pointer, raw jsontext.Value) {
	switch raw.Kind() {
	case '"':
		var id string
		if json.Unmarshal(raw, &id) == nil {
			r.character(p, id)
		}
	case '{':
		var inventory map[string]jsontext.Value
		if json.Unmarshal(raw, &inventory) == nil {
			for _, k := range slices.Sorted(maps.Keys(inventory)) {
				if v := inventory[k]; v.Kind() == '"' {
					r.value(ptr(p, k), v)
				}
			}
		}
	}
}

func (r *renamer) set(p jsontext.Pointer, s *Scenario, set map[string]jsontext.Value) {
	for _, key := range slices.Sorted(maps.Keys(set)) {
		q := ptr(p, key)
		switch key {
		case "scene.location":
			var id string
			if json.Unmarshal(set[key], &id) == nil {
				r.location(q, id)
			}
		case "scene.present":
			var ids []string
			if json.Unmarshal(set[key], &ids) == nil {
				r.characters(q, ids)
			}
		default:
			path := strings.Split(key, ".")
			n := 2
			if path[0] == "characters" || path[0] == "worlds" {
				n = 3
			}
			if len(path) < n || len(path) > n+1 || path[0] != "state" && n == 2 {
				continue
			}
			v := r.variable(s, ownVars{}, path[:n])
			if v == nil {
				continue
			}
			if v.Type == "character" && r.person() {
				r.value(q, set[key])
			}
			if n == 3 && r.ownerID(path) {
				path[1] = r.id
			}
			if v == r.target {
				path[n-1] = r.id
			}
			if len(path) > n && r.person() && v.Per == "cast" && path[n] == r.old {
				path[n] = r.id
			}
			if to := strings.Join(path, "."); to != key {
				_, clash := set[to]
				r.move(p, key, to, clash)
			}
		}
	}
}

func (r *renamer) variable(s *Scenario, own ownVars, path []string) *Variable {
	if s != nil {
		own = ownVars{}
	}
	return declaredVariable(path, s, r.names, own)
}

func (r *renamer) ownerID(path []string) bool {
	return path[1] == r.old && (path[0] == "characters" && targets[Character](r) || path[0] == "worlds" && targets[World](r))
}

func (r *renamer) text(p jsontext.Pointer, text string, s *Scenario, own ownVars) {
	if !strings.Contains(text, r.old) {
		return
	}
	tokens, invalid := macro.Parse(text)
	if invalid {
		r.leave(p)
		return
	}
	var edits []int
	for t := range macro.All(tokens) {
		if t.Kind != macro.State {
			continue
		}
		v := r.variable(s, own, t.Path)
		if v == nil {
			continue
		}
		if r.ownerID(t.Path) {
			edits = append(edits, t.Offset+3+len(t.Path[0]))
		}
		if v == r.target {
			edits = append(edits, t.Offset+3+len(strings.Join(t.Path[:len(t.Path)-1], ".")))
		}
		if r.person() && v.Per == "cast" && t.Key == r.old {
			edits = append(edits, t.KeyAt)
		}
	}
	r.edit(p, text, edits)
}

func (r *renamer) condition(p jsontext.Pointer, expr string, s *Scenario, own ownVars) {
	if !r.word.MatchString(expr) {
		return
	}
	selections, literals, err := condition.Uses(expr)
	if err != nil {
		r.leave(p)
		return
	}
	var edits []int
	for _, sel := range selections {
		v := r.variable(s, own, sel.Names)
		if v == nil {
			continue
		}
		if r.ownerID(sel.Names) {
			edits = append(edits, sel.At[1])
		}
		if v == r.target {
			edits = append(edits, sel.At[len(sel.At)-1])
		}
		if r.person() && v.Per == "cast" && sel.Key != nil && sel.Key.Value == r.old {
			edits = append(edits, sel.Key.At)
		}
	}
	for _, l := range literals {
		if l.Value != r.old {
			continue
		}
		var refers bool
		switch l.Of {
		case condition.CharacterID:
			refers = r.person()
		case condition.LocationID:
			refers = targets[Location](r)
		case condition.ScenarioID:
			refers = targets[Scenario](r)
		case condition.OwnerID:
			switch target := r.target.(type) {
			case *Scenario:
				refers = s == target
			case *Character:
				refers = own.vars == &target.Variables
			case *World:
				refers = own.vars == &target.Variables
			}
		case condition.OpeningID:
			if !targets[Opening](r) {
				continue
			}
			if s != nil {
				refers = opening(s, r.old) == r.target
			} else {
				// A character can join any scenario (Format 11.2).
				for j := range r.scenarios {
					sc := &r.scenarios[j]
					if o := opening(sc, r.old); o != nil && o != r.target || opening(sc, r.id) != nil {
						r.leave(p)
						return
					}
				}
				refers = true
			}
		default:
			if l.Variable != nil && r.person() {
				v := r.variable(s, own, l.Variable)
				refers = v != nil && v.Type == "character"
			}
		}
		if refers {
			edits = append(edits, l.At)
		}
	}
	r.edit(p, expr, edits)
}

func (r *renamer) edit(p jsontext.Pointer, text string, edits []int) {
	if len(edits) == 0 {
		return
	}
	slices.Sort(edits)
	var b strings.Builder
	last := 0
	for _, at := range edits {
		b.WriteString(text[last:at])
		b.WriteString(r.id)
		last = at + len(r.old)
	}
	b.WriteString(text[last:])
	r.replace(p, b.String())
}

// opening returns the opening of s with the ID id, or nil.
func opening(s *Scenario, id string) *Opening {
	if s == nil {
		return nil
	}
	i := slices.IndexFunc(s.Openings, func(o Opening) bool { return o.ID == id })
	if i < 0 {
		return nil
	}
	return &s.Openings[i]
}

// character rewrites a reference to a character, at p.
func (r *renamer) character(p jsontext.Pointer, id string) {
	if r.person() && id == r.old {
		r.replace(p, r.id)
	}
}

// world rewrites a reference to a world, at p.
func (r *renamer) world(p jsontext.Pointer, id string) {
	if targets[World](r) && id == r.old {
		r.replace(p, r.id)
	}
}

// location rewrites a reference to a location, at p.
func (r *renamer) location(p jsontext.Pointer, id string) {
	if targets[Location](r) && id == r.old {
		r.replace(p, r.id)
	}
}

// characters rewrites the references to characters in the list at p.
func (r *renamer) characters(p jsontext.Pointer, ids []string) {
	for i, id := range ids {
		r.character(ptr(p, i), id)
	}
}

func (r *renamer) move(p jsontext.Pointer, from, to string, clash bool) {
	if clash {
		r.leave(ptr(p, from))
		return
	}
	r.ops = append(r.ops, operation{Op: "move", From: string(ptr(p, from)), Path: string(ptr(p, to))})
}

func (r *renamer) replace(p jsontext.Pointer, s string) {
	r.ops = append(r.ops, operation{Op: "replace", Path: string(p), Value: quote(s)})
}

// leave records p as a place the renaming leaves as written.
func (r *renamer) leave(p jsontext.Pointer) {
	if !slices.Contains(r.left, string(p)) {
		r.left = append(r.left, string(p))
	}
}

// quote returns s as a JSON string.
func quote(s string) jsontext.Value {
	q, _ := jsontext.AppendQuote(nil, s) // s is valid UTF-8, from the typed model
	return q
}
