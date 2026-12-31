package troupe

import (
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/TroupesAI/troupe-go/internal/condition"
	"github.com/TroupesAI/troupe-go/internal/keywords"
)

// Point is where entries and conditions are evaluated (Format 10.1).
type Point struct {
	play      *Play
	state     *state
	recipient string
	within    []string
	scanned   []string // folded text of each known part
	entries   []Entry
	entryAt   map[string]string
}

// PointAt returns the evaluation point after recent. Pass a character ID,
// "narrator" for a narrator reply or "" when no message is being written.
// With no recipient, activation and conditions use the narrator's knowledge
// but {{char}} in scenario and world text stays literal (Format 9, 10.1).
//
// Supply the path in order and the state before it. A suffix suffices if
// it covers the last 20 visible messages with content in the current and
// preceding rounds (Format 7.2). With no messages the point is at before.
func (pl *Play) PointAt(before State, recent []Message, recipient string) *Point {
	p := &Point{play: pl, state: before.s.clone(), recipient: recipient}
	// Skip older content before folding. A long path may have a single round.
	first := len(recent)
	for n := 0; first > 0 && n < 20; {
		first--
		if !flag(recent[first].Hidden) && len(recent[first].Content) > 0 {
			n++
		}
	}
	type speech struct {
		round int
		text  string
	}
	var parts []speech
	owned := &ownership{}
	for i := range recent {
		m := &recent[i]
		pl.apply(p.state, m, owned)
		if i < first || flag(m.Hidden) {
			continue
		}
		for j := range m.Content {
			part := &m.Content[j]
			if part.Type != "" && part.Type != "text" || !pl.knowsPart(recipient, m, part, p.state.present) {
				continue
			}
			text := part.Text
			if speaker := m.Speaker(part); speaker != "" {
				text = p.State().CharacterName(speaker) + ": " + text
			}
			parts = append(parts, speech{p.state.round, text})
		}
	}
	for _, part := range parts {
		if part.round >= p.state.round-1 {
			p.scanned = append(p.scanned, keywords.Fold(part.text))
		}
	}
	p.within = p.State().within()
	p.entries, p.entryAt = p.state.sessionEntries()
	return p
}

// State returns the state at the point.
func (p *Point) State() State {
	return State{p.play.scope, p.state}
}

// Share scans across keywords and hit() in one evaluation. Keep the
// cache local so callers can evaluate the same point concurrently.
func (p *Point) matcher() func(string) bool {
	cache := map[string]bool{}
	return func(keyword string) bool {
		if found, ok := cache[keyword]; ok {
			return found
		}
		found := slices.ContainsFunc(p.scanned, keywords.Compile(keyword).Match)
		if len(cache) == 8192 {
			clear(cache)
		}
		cache[keyword] = found
		return found
	}
}

var errCondition = errors.New("troupe: CONDITION_ERROR")

// Eval evaluates an entry condition for its owner, the part of its
// reference before the last slash (Format 2.4, 10). A syntax, name or type
// error returns false and an error, including a variable lost after a
// revision (Format 11.6). A runtime error returns false without an error.
func (p *Point) Eval(expr, owner string) (bool, error) {
	return p.eval(expr, owner, p.matcher())
}

func (p *Point) eval(expr, owner string, hit func(string) bool) (bool, error) {
	if utf8.RuneCountInString(expr) > maxCondition {
		return false, errCondition
	}
	sc := p.play.scope
	kind, id, ok := strings.Cut(owner, "/")
	if !ok {
		id = owner
	}
	var own ownVars
	char := characterID(p.recipient)
	switch kind {
	case "characters":
		char = id
		if c := sc.all.characters[id]; c != nil {
			own = c.own()
		}
	case "worlds":
		if w := sc.all.worlds[id]; w != nil {
			own = w.own()
		}
	}
	prg := condition.Parse(expr)
	if !prg.Valid(func(sel *condition.Selection) condition.Kind {
		if (sel.Names[0] == "own") != (kind == "characters" || kind == "worlds") {
			return 0
		}
		b := sc.byName[fullName(sel.Names, own.prefix)]
		if b == nil {
			return 0
		}
		return conditionKind(b.v, sel)
	}) {
		return false, errCondition
	}
	s := p.state
	return prg.Eval(func(sel *condition.Selection) any {
		name := fullName(sel.Names, own.prefix)
		switch name {
		case "scene.location":
			return s.location
		case "scene.present":
			return s.present
		case "scene.players":
			return s.players
		case "scene.within":
			return p.within
		case "round":
			return int64(s.round)
		case "elapsed":
			return elapsed(s.beforeTurnAt, s.turnAt)
		case "hour", "weekday":
			t, err := time.ParseInLocation(time.RFC3339, s.playerAt, time.UTC)
			if err != nil {
				return nil
			}
			if name == "hour" {
				return int64(t.Hour())
			}
			return int64((int(t.Weekday())+6)%7 + 1)
		case "opening":
			return s.opening
		case "scenario":
			return sc.scenario.ID
		case "char":
			return char
		case "player":
			return s.player
		case "self":
			return id
		}
		if sel.Key == nil && sel.Computed == "" {
			x, _ := s.get(sc, name)
			return x
		}
		key := ""
		if sel.Key != nil {
			key = sel.Key.Value
		}
		return p.State().lookup(sc.byName[name], key, sel.Computed, char)
	}, hit), nil
}

// elapsed uses the integral seconds and compares all fractional digits.
// time.Duration overflows for large gaps and time.Time discards digits
// after the ninth (Format 10.1).
func elapsed(before, at string) any {
	from, err1 := time.ParseInLocation(time.RFC3339, before, time.UTC)
	to, err2 := time.ParseInLocation(time.RFC3339, at, time.UTC)
	if err1 != nil || err2 != nil {
		return nil
	}
	fraction := func(s string) string {
		_, digits, ok := strings.Cut(s, ".")
		if !ok {
			return ""
		}
		return strings.TrimRight(digits[:strings.IndexAny(digits, "Z+-")], "0")
	}
	n := to.Unix() - from.Unix()
	if fraction(at) < fraction(before) {
		n--
	}
	if n < 0 {
		return nil
	}
	return n
}

func validCondition(expr string, scenario *Scenario, n *names, own ownVars, sessionEntry bool) bool {
	return condition.Parse(expr).Valid(func(sel *condition.Selection) condition.Kind {
		path := sel.Names
		// Even a missing definition needs a legal owner ID (Format 2.3, 10.2).
		if len(path) == 3 && (slices.Contains(reservedOwnerIDs, path[1]) || path[0] == "worlds" && path[1] == "you") {
			return 0
		}
		if sessionEntry && (path[0] == "state" || path[0] == "characters" && n.characters[path[1]] == nil || path[0] == "worlds" && n.worlds[path[1]] == nil) {
			return condition.Deferred
		}
		v := declaredVariable(path, scenario, n, own)
		if v != nil && !v.hasType() {
			return condition.Deferred
		}
		return conditionKind(v, sel)
	})
}

func conditionKind(v *Variable, sel *condition.Selection) condition.Kind {
	if v == nil {
		return 0
	}
	if sel.Key != nil || sel.Computed != "" {
		if v.Per == "" {
			return 0
		}
	} else if v.Per != "" {
		return condition.Map
	}
	switch v.Type {
	case "bool":
		return condition.Bool
	case "int":
		return condition.Int
	case "string", "enum", "character":
		return condition.String
	case "set":
		return condition.Strings
	}
	return 0
}

// Characters and worlds read only their own variables, with own. A
// scenario may read a variable whose owner isn't in use (Format 8.2).
func declaredVariable(path []string, scenario *Scenario, n *names, own ownVars) *Variable {
	if path[0] == "own" {
		return variableOf(own.list(), path[1])
	}
	if own.vars != nil {
		return nil
	}
	switch path[0] {
	case "state":
		if scenario != nil {
			return variableOf(scenario.Variables, path[1])
		}
	case "characters":
		if c := n.characters[path[1]]; c != nil {
			return variableOf(c.Variables, path[2])
		}
	case "worlds":
		if w := n.worlds[path[1]]; w != nil {
			return variableOf(w.Variables, path[2])
		}
	}
	return nil
}

func fullName(path []string, prefix string) string {
	if path[0] == "own" {
		return prefix + path[1]
	}
	return strings.Join(path, ".")
}

func (s State) lookup(b *binding, key, computed, char string) any {
	if !s.s.inUse(s.scope, b) {
		return nil
	}
	switch computed {
	case "char":
		key = char
	case "player":
		key = s.s.player
	}
	if computed != "" && key == "" {
		return nil
	}
	switch b.v.Per {
	case "cast":
		if s.s.joined[key] {
			return s.s.value(b, key)
		}
	case "*":
		m := s.s.value(b, "").(map[string]any)
		if x, ok := m[key]; ok {
			return x
		}
		return zero(b.v)
	}
	return nil
}
