package troupe

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"iter"
	"maps"
	"slices"
	"strconv"
	"unicode/utf8"

	"github.com/TroupesAI/troupe-go/internal/macro"
)

// Format 15.3 checks each document independently, even in a package.
func (c *checker) checkStory(st *Story) {
	c.names = newNames(st, nil)
	c.seats = map[string]bool{}
	for i := range st.Scenarios {
		sc := &st.Scenarios[i]
		if sc.Cast == nil {
			c.seats["you"] = true
		}
		for _, m := range sc.Cast {
			if m.Seat != "" {
				c.seats[m.Seat] = true
			}
		}
	}
	c.definitions(st.Characters, st.Worlds)
	if c.full {
		return
	}
	for i, sc := range st.Scenarios {
		c.unique(c.owners, sc.ID, ptr("", "scenarios", i, "id"))
	}
	// Bind only valid owner IDs. Repeating an oversized prefix for
	// each variable could multiply the input size a thousandfold.
	sc := scope{byName: map[string]*binding{}, openingKeys: c.seats}
	for id, ch := range c.characters {
		if macro.IsAuthorID(id) {
			sc.openingKeys[id] = false
			sc.bind(id, ch.own())
		}
	}
	for id, w := range c.worlds {
		if macro.IsAuthorID(id) {
			sc.bind(id, w.own())
		}
	}
	for i := range st.Scenarios {
		if c.full {
			return
		}
		c.scenario(&st.Scenarios[i], i, sc.byName)
	}
}

type checker struct {
	*names
	seats, owners map[string]bool
	ids           map[string]bool
	head          string
	at            place
	diags         []Diagnostic
	failures      map[failure]Code
	full          bool // past maxFailures
	unreadable    bool
}

// place is a document the diagnostics are in: the story, a session's header
// or one of its messages.
type place struct {
	line    int
	message string
}

var (
	inStory  = place{}
	inHeader = place{line: 1}
)

// validID returns id when it is a valid message ID, and "" otherwise, so a
// diagnostic's Message is always an ID.
func validID(id string) string {
	if messageID.MatchString(id) {
		return id
	}
	return ""
}

// A legal key can fail to resolve independently of a bad value at the
// same pointer. An invalid name rules out the whole member (Format 15.3).
type failure struct {
	line int
	at   jsontext.Pointer
	key  bool
}

func (c *checker) report(code Code, p jsontext.Pointer) {
	c.record(code, p, false)
}

// Check maps in key order so the same failures fill the report each time.
func (c *checker) keys(p jsontext.Pointer, m map[string]jsontext.Value) iter.Seq2[string, jsontext.Pointer] {
	return func(yield func(string, jsontext.Pointer) bool) {
		if c.full {
			return
		}
		for _, key := range slices.Sorted(maps.Keys(m)) {
			q := p.AppendToken(key)
			if c.full || !c.badName(q) && !yield(key, q) {
				return
			}
		}
	}
}

func (c *checker) badName(p jsontext.Pointer) bool {
	return c.failures[failure{c.at.line, p, true}] == CodeSchema
}

func (c *checker) record(code Code, p jsontext.Pointer, key bool) {
	d := Diagnostic{Code: code, Line: c.at.line, Message: c.at.message, Pointer: string(p)}
	if code == CodeUnreadable && !c.unreadable {
		c.unreadable = true
		c.diags = []Diagnostic{d}
	}
	if c.full || c.unreadable {
		return
	}
	f := failure{c.at.line, p, key}
	if c.failures[f] != "" {
		return
	}
	if c.failures == nil {
		c.failures = map[failure]Code{}
	}
	c.failures[f] = code
	// Identical diagnostics for a key and value are indistinguishable.
	if c.failures[failure{c.at.line, p, !key}] != code {
		c.diags = append(c.diags, d)
		c.full = len(c.diags) > maxFailures
	}
}

// ptr appends tokens, each a string or an int, to p.
func ptr(p jsontext.Pointer, tokens ...any) jsontext.Pointer {
	for _, t := range tokens {
		switch t := t.(type) {
		case string:
			p = p.AppendToken(t)
		case int:
			p = p.AppendToken(strconv.Itoa(t))
		}
	}
	return p
}

func (c *checker) unique(seen map[string]bool, id string, p jsontext.Pointer) {
	if id == "" {
		return
	}
	if seen[id] {
		c.report(CodeDuplicateID, p)
	}
	seen[id] = true
}

func (c *checker) definitions(chars []Character, worlds []World) {
	c.owners = map[string]bool{}
	for i := range chars {
		if c.full {
			return
		}
		ch, p := &chars[i], ptr("", "characters", i)
		c.unique(c.owners, ch.ID, ptr(p, "id"))
		own := ch.own()
		c.text(ptr(p, "description"), ch.Description, nil, own, false)
		c.text(ptr(p, "summary"), ch.Summary, nil, own, false)
		for j, exchange := range ch.Examples {
			for k, l := range exchange {
				if c.full {
					return
				}
				if l.Speaker != "char" && l.Speaker != "player" && c.unknownCharacter(l.Speaker) {
					c.report(CodeUnknownReference, ptr(p, "examples", j, k, "speaker"))
				}
				if c.invalidText(l.Text, nil, own, false) {
					c.report(CodeInvalidMacro, ptr(p, "examples", j, k, "text"))
				}
			}
		}
		c.entries(p, ch.Entries, nil, own)
		c.variables(p, ch.Variables, nil, own)
	}
	locations := map[string]bool{}
	for i := range worlds {
		if c.full {
			return
		}
		w, p := &worlds[i], ptr("", "worlds", i)
		c.unique(c.owners, w.ID, ptr(p, "id"))
		own := w.own()
		c.text(ptr(p, "description"), w.Description, nil, own, false)
		for j, l := range w.Locations {
			if c.full {
				return
			}
			q := ptr(p, "locations", j)
			c.unique(locations, l.ID, ptr(q, "id"))
			c.text(ptr(q, "description"), l.Description, nil, own, false)
		}
		c.entries(p, w.Entries, nil, own)
		c.variables(p, w.Variables, nil, own)
	}
	if !c.full {
		c.parents(worlds)
	}
}

func (c *checker) scenario(s *Scenario, i int, shared map[string]*binding) {
	p := ptr("", "scenarios", i)
	c.text(ptr(p, "premise"), s.Premise, s, ownVars{}, false)
	c.text(ptr(p, "briefing"), s.Briefing, s, ownVars{}, false)
	cast := map[string]bool{}
	for j, m := range s.Cast {
		if c.full {
			return
		}
		q := ptr(p, "cast", j)
		if m.Seat != "" {
			if c.owners[m.Seat] {
				c.report(CodeDuplicateID, ptr(q, "seat"))
			}
			c.unique(cast, m.Seat, ptr(q, "seat"))
		} else {
			c.unique(cast, m.Character, ptr(q, "character"))
			if macro.IsAuthorID(m.Character) && c.characters[m.Character] == nil {
				c.report(CodeUnknownReference, ptr(q, "character"))
			}
		}
		c.text(ptr(q, "notes"), m.Notes, s, ownVars{}, false)
	}
	if s.Worlds != nil {
		seen := map[string]bool{}
		for j, id := range *s.Worlds {
			if c.full {
				return
			}
			q := ptr(p, "worlds", j)
			c.unique(seen, id, q)
			if macro.IsAuthorID(id) && c.worlds[id] == nil {
				c.report(CodeUnknownReference, q)
			}
		}
	}
	c.entries(p, s.Entries, s, ownVars{})
	c.variables(p, s.Variables, s, ownVars{})
	seen := map[string]bool{}
	var sc *scope
	for j, o := range s.Openings {
		if c.full {
			return
		}
		q := ptr(p, "openings", j)
		c.unique(seen, o.ID, ptr(q, "id"))
		for k, part := range o.Content {
			if c.full {
				return
			}
			if part.Speaker != "narrator" && c.unknownCharacter(part.Speaker) {
				c.report(CodeUnknownReference, ptr(q, "content", k, "speaker"))
			}
			if len(part.KnownBy) > 0 {
				c.audience(ptr(q, "content", k), part.KnownBy)
			}
			if c.invalidText(part.Text, s, ownVars{}, true) {
				c.report(CodeInvalidMacro, ptr(q, "content", k, "text"))
			}
			if c.invalidText(part.Alt, s, ownVars{}, true) {
				c.report(CodeInvalidMacro, ptr(q, "content", k, "alt"))
			}
		}
		if !c.full && len(o.Set) > 0 {
			if sc == nil {
				sc = &scope{byName: maps.Clone(shared), openingKeys: c.seats}
				sc.bind(s.ID, s.own())
			}
			c.opening(ptr(q, "set"), o.Set, sc)
		}
	}
}

func (c *checker) header(h *SessionHeader) {
	c.names = newNames(&Story{Characters: h.Characters, Worlds: h.Worlds}, nil)
	c.definitions(h.Characters, h.Worlds)
	c.ids = map[string]bool{}
	c.head = h.Head
}

func (c *checker) message(m *Message) {
	if m.Parent != "" && !c.ids[m.Parent] && validID(m.Parent) != "" {
		c.report(CodeUnknownReference, "/parent")
	}
	c.unique(c.ids, c.at.message, "/id")
	if len(m.Entries) > 0 {
		c.entries("", m.Entries, nil, ownVars{})
	}
}

func (c *checker) checkHead() {
	if c.head != "" && !c.ids[c.head] && validID(c.head) != "" {
		c.at = inHeader
		c.report(CodeUnknownReference, "/head")
	}
}

func (c *checker) entries(p jsontext.Pointer, entries []Entry, s *Scenario, own ownVars) {
	seen := map[string]bool{}
	for i, e := range entries {
		if c.full {
			return
		}
		q := ptr(p, "entries", i)
		c.unique(seen, e.ID, ptr(q, "id"))
		message := c.at.line > 1
		if !message {
			c.audience(q, e.KnownBy)
			c.text(ptr(q, "text"), e.Text, s, own, true)
		}
		if !c.full && e.When != "" && utf8.RuneCountInString(e.When) <= maxCondition && !validCondition(e.When, s, c.names, own, message) {
			c.report(CodeConditionError, ptr(q, "when"))
		}
	}
}

func (c *checker) text(p jsontext.Pointer, text string, s *Scenario, own ownVars, random bool) {
	if c.invalidText(text, s, own, random) {
		c.report(CodeInvalidMacro, p)
	}
}

func (c *checker) invalidText(text string, s *Scenario, own ownVars, random bool) bool {
	return !c.full && text != "" && utf8.RuneCountInString(text) <= maxText && !validMacros(text, s, c.names, own, random)
}

func (c *checker) audience(p jsontext.Pointer, ids Audience) {
	for i, id := range ids {
		if c.full {
			return
		}
		if id != "narrator" && id != "everyone" && c.unknownCharacter(id) {
			c.report(CodeUnknownReference, ptr(p, "knownBy", i))
		}
	}
}

func (c *checker) character(id string, p jsontext.Pointer) {
	if c.unknownCharacter(id) {
		c.report(CodeUnknownReference, p)
	}
}

func (c *checker) unknownCharacter(id string) bool {
	return c.at == inStory && macro.IsAuthorID(id) && !slices.Contains(reservedOwnerIDs, id) && c.characters[id] == nil && !c.seats[id]
}

// Format 15.3 forbids cycles within each document. A header's parent
// outside the header can be supplied by a story.
func (c *checker) parents(worlds []World) {
	type location struct {
		p      jsontext.Pointer
		parent string
	}
	var locs []location
	index := map[string]int{}
	for i, w := range worlds {
		for j, l := range w.Locations {
			if _, ok := index[l.ID]; !ok {
				index[l.ID] = len(locs)
			}
			locs = append(locs, location{ptr("", "worlds", i, "locations", j, "parent"), l.Parent})
		}
	}
	// Each location has at most one parent, so a walk from a location not yet
	// seen ends at one without a parent, or at one seen before: on this walk,
	// which closes a cycle, or on an earlier one.
	const (
		unseen = iota
		walking
		done
	)
	state := make([]int, len(locs))
	for start := range locs {
		var path []int
		i := start
		for i >= 0 && state[i] == unseen {
			state[i] = walking
			path = append(path, i)
			next, ok := index[locs[i].parent]
			switch {
			case locs[i].parent == "":
				i = -1
			case !ok:
				if c.at == inStory && macro.IsAuthorID(locs[i].parent) {
					c.report(CodeUnknownReference, locs[i].p)
				}
				i = -1
			default:
				i = next
			}
		}
		if i >= 0 && state[i] == walking {
			// One broken link suffices to open the cycle (Format 15.3).
			c.report(CodeUnknownReference, locs[path[len(path)-1]].p)
		}
		for _, j := range path {
			state[j] = done
		}
	}
}

func (c *checker) variables(p jsontext.Pointer, vars []Variable, s *Scenario, own ownVars) {
	seen := map[string]bool{}
	for i := range vars {
		if c.full {
			return
		}
		v, q := &vars[i], ptr(p, "variables", i)
		c.unique(seen, v.ID, ptr(q, "id"))
		c.text(ptr(q, "description"), v.Description, s, own, false)
		if v.contradictoryBounds() {
			c.report(CodeInvalidValue, ptr(q, "min"))
		}
		values := index(v.Values)
		if v.Initial != nil {
			c.authored(ptr(q, "initial"), v, values, v.Initial)
		}
		for id, at := range c.keys(ptr(q, "initialFor"), v.InitialFor) {
			if c.unknownCharacter(id) {
				c.record(CodeUnknownReference, at, true)
			}
			c.authoredKey(at, v, values, v.InitialFor[id])
		}
	}
}

func (c *checker) opening(p jsontext.Pointer, set map[string]jsontext.Value, sc *scope) {
	for key, q := range c.keys(p, set) {
		raw := set[key]
		switch key {
		case "scene.present":
			var ids []string
			if json.Unmarshal(raw, &ids, lenient) == nil {
				for j, id := range ids {
					c.character(id, ptr(q, j))
				}
			}
		case "scene.location":
			var id string
			if json.Unmarshal(raw, &id) == nil && macro.IsAuthorID(id) && c.locations[id].Location == nil {
				c.report(CodeUnknownReference, q)
			}
		case "scene.players": // forbidden by the schema
		default:
			if b, _, ok := sc.openingVariable(key); ok {
				c.authored(q, b.v, b.values, raw)
			} else {
				c.record(CodeUnknownReference, q, true)
			}
		}
	}
}

func (v *Variable) contradictoryBounds() bool {
	return v.Type == "int" && v.Min != nil && v.Max != nil && *v.Min > *v.Max
}

// Format 8.5 checks authored values against the declaration. Values
// recorded by a session survive changes to that declaration (Format 8.6).
func (c *checker) authored(p jsontext.Pointer, v *Variable, values map[string]int, raw jsontext.Value) {
	if v.Per != "*" {
		c.authoredKey(p, v, values, raw)
		return
	}
	if c.full || !v.hasType() {
		return
	}
	var members map[string]jsontext.Value
	if json.Unmarshal(raw, &members) != nil {
		c.report(CodeInvalidValue, p)
		return
	}
	for k, q := range c.keys(p, members) {
		c.authoredKey(q, v, values, members[k])
	}
}

func (c *checker) authoredKey(p jsontext.Pointer, v *Variable, values map[string]int, val jsontext.Value) {
	if c.full || !v.hasType() {
		return
	}
	if val.Kind() == '{' || val.Kind() == '[' && v.Type != "set" {
		c.report(CodeInvalidValue, p)
		return
	}
	// The schema checks set items and uniqueness. Only membership
	// in the variable's list of choices depends on the declaration.
	if v.Type == "set" && val.Kind() == '[' {
		if len(values) == 0 {
			return
		}
		var items []string
		_ = json.Unmarshal(val, &items, lenient)
		for i, item := range items {
			if _, listed := values[item]; !listed {
				c.report(CodeInvalidValue, ptr(p, i))
			}
		}
		return
	}
	var x any
	_ = json.Unmarshal(val, &x)
	// Impossible bounds or missing choices still leave the type known.
	checkRange := !v.contradictoryBounds() && (v.Type != "enum" || len(values) > 0)
	if _, ok := keyValue(v, values, x, checkRange); !ok {
		c.report(CodeInvalidValue, p)
	} else if v.Type == "character" {
		c.character(x.(string), p)
	}
}

// CheckChanges checks a proposed message set against the variables in use
// before the message and the guidance for by ("player" or "model", Format
// 8.1). Scene references must name definitions in this play. Diagnostics
// point into the proposed message. Replay never applies these checks.
func (pl *Play) CheckChanges(before State, by string, set map[string]jsontext.Value) []Diagnostic {
	names := pl.scope.all
	var diags []Diagnostic
	report := func(code Code, p jsontext.Pointer) {
		diags = append(diags, Diagnostic{Code: code, Pointer: string(p)})
	}
	for key, raw := range set {
		p := ptr("/set", key)
		switch key {
		case "scene.location":
			var id string
			if raw.Kind() != '"' || json.Unmarshal(raw, &id) != nil {
				report(CodeInvalidValue, p)
			} else if id != "" && names.locations[id].Location == nil {
				report(CodeUnknownReference, p)
			}
			continue
		case "scene.players", "scene.present":
			var ids []string
			if raw.Kind() != '[' || json.Unmarshal(raw, &ids) != nil || len(ids) > 1000 || len(index(ids)) != len(ids) {
				report(CodeInvalidValue, p)
				continue
			}
			for i, id := range ids {
				if names.characters[id] == nil {
					report(CodeUnknownReference, ptr(p, i))
				}
			}
			continue
		}
		b, _, ok := before.variable(key)
		if !ok {
			report(CodeUnknownReference, p)
			continue
		}
		v := b.v
		if (by != "model" || v.By != nil) && !slices.Contains(v.By, by) {
			report(CodeBy, p)
		}
		x, ok := value(v, b.values, raw)
		if !ok {
			report(CodeInvalidValue, p)
			continue
		}
		if v.Type == "character" {
			if m, ok := x.(map[string]any); ok {
				for k, id := range m {
					if id != "" && names.characters[id.(string)] == nil {
						report(CodeUnknownReference, ptr(p, k))
					}
				}
			} else if x != "" && names.characters[x.(string)] == nil {
				report(CodeUnknownReference, p)
			}
		}
		if !flag(v.OneWay) && v.MaxStep == 0 {
			continue
		}
		old, _ := before.Get(key)
		if flag(v.OneWay) && backward(b, old, x) {
			report(CodeOneWay, p)
		}
		if by == "model" && v.MaxStep > 0 {
			delta := x.(int64) - old.(int64)
			if delta > v.MaxStep || delta < -v.MaxStep {
				report(CodeMaxStep, p)
			}
		}
	}
	return sortDiagnostics(diags)
}

// backward reports whether x, a value of b's variable, moves back from old,
// as oneWay rules out: a number that falls, a bool that turns false, a set
// that loses a member, or an enum that moves earlier in values (Format 8.1).
func backward(b *binding, old, x any) bool {
	switch b.v.Type {
	case "int":
		return x.(int64) < old.(int64)
	case "bool":
		return old.(bool) && !x.(bool)
	case "enum":
		return b.values[x.(string)] < b.values[old.(string)]
	case "set":
		members := index(x.([]string))
		return slices.ContainsFunc(old.([]string), func(m string) bool {
			_, ok := members[m]
			return !ok
		})
	}
	return false
}
