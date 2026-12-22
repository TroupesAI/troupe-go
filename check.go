package troupe

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"math/big"
	"slices"
	"strconv"
	"strings"

	"github.com/TroupesAI/troupe-go/internal/condition"
	"github.com/TroupesAI/troupe-go/internal/keywords"
	"github.com/TroupesAI/troupe-go/internal/macro"
)

// Check runs the checks of Format 15.3 that reading leaves: IDs, references,
// state keys and values, messages and players. st is a story that read
// without UNREADABLE, and s, when not nil, a session played with it.
//
// The story is checked once for each of its scenarios, as written and played
// without players, whether or not a session comes with it. A session is then
// checked against its scenario (conformance README section 2). When its
// scenario names none, it is reported only as UNKNOWN_SCENARIO, and not at
// all when it is missing, which is the schema's (Format 15.3).
// Diagnostics are sorted as reading's are, and their File is empty.
func Check(st *Story, s *Session) []Diagnostic {
	c := &checker{
		st:            st,
		names:         newNames(st, nil),
		seenOwners:    map[string]bool{},
		seenLocations: map[string]bool{},
		envs:          map[any]*condition.Env{},
	}
	c.owners(inStory, st.Characters, st.Worlds)
	c.scenarios()
	if s != nil {
		scenario := scenarioIndex(st, s.Header.Scenario)
		switch {
		case scenario >= 0:
			c.s = s
			c.add(s.Header.Characters, s.Header.Worlds)
			c.owners(inHeader, s.Header.Characters, s.Header.Worlds)
			c.session(scenario)
		case s.Header.Scenario != "":
			c.report(CodeUnknownScenario, inHeader, "/scenario")
		}
	}
	return sortDiagnostics(c.diags)
}

// CheckChanges judges the changes of a message not yet recorded, given before,
// the state at its parent. Each state key is judged as Check judges a recorded
// change's (Format 8.5), and against its variable's by, maxStep and oneWay,
// which Format 8.1 leaves to whoever records a change: the scene has no by,
// and an opening's change is held to none of them. Each change is judged
// against the state the ones before it leave. oneWay compares a state key's
// value there with the one the change gives it. maxStep bounds the sum of the
// moves of the message's changes by "model", either way, each from the state
// key's value before the change to the one it gives it, and is reported at the
// last that sets the state key validly. Values are compared normalized, an
// absent key of a "*" map counting as the default (Format 8.3, 8.6).
//
// It returns a Diagnostic for each rule a state key breaks, sorted as Check's
// are, with Line 0 and the state key's Pointer within the message, such as
// "/changes/0/set/state.bell". Changes it accepts get none from Check once
// recorded as given; a caller that drops a refused change judges the rest
// again. Each change's by and set are as the schema requires, and only a
// root's first change is by "opening" (Format 11.1).
func (pl *Play) CheckChanges(before State, changes []Change) []Diagnostic {
	sc := pl.scope
	c := &checker{names: sc.all}
	s, owned := before.s.clone(), map[string]bool{}
	steps := map[string]*step{}
	for j := range changes {
		ch := &changes[j]
		p := ptr("", "changes", j, "set")
		c.set(place{}, p, ch.Set, sc.variable)
		c.rules(sc, s, p, ch, steps)
		c.mapLimit(sc, place{}, p, ch.Set, sc.apply(s, ch.Set, nil, owned))
	}
	for key, sp := range steps {
		if sp.moved.CmpAbs(big.NewInt(sp.max)) > 0 {
			c.report(CodeMaxStep, place{}, ptr(sp.at, key))
		}
	}
	return sortDiagnostics(c.diags)
}

// step is how far a message's changes by "model" move a state key of a variable
// with maxStep, and the last of them that sets it. The sum is a big.Int
// since changes by others between them bound it only by the number of
// changes.
type step struct {
	moved big.Int
	max   int64
	at    jsontext.Pointer
}

type checker struct {
	st *Story
	s  *Session // nil until the session's checks
	// names are what references can name: the story's, and once its checks
	// begin, the session's.
	*names
	// seenOwners and seenLocations are the IDs seen so far, for DUPLICATE_ID:
	// those of characters, worlds and scenarios, and those of locations.
	// Duplicates are reported at each ID after the first, in the order of
	// conformance README section 3.4.
	seenOwners    map[string]bool
	seenLocations map[string]bool
	// envs are the environments of conditions, by scenario and owner, and
	// whether the session's names are in them.
	envs  map[any]*condition.Env
	diags []Diagnostic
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

func inMessage(i int, m *Message) place {
	return place{line: i + 2, message: validID(m.ID)}
}

// validID returns id when it is a valid message ID, and "" otherwise, so a
// diagnostic's Message is always an ID.
func validID(id string) string {
	if messageID.MatchString(id) {
		return id
	}
	return ""
}

func (c *checker) report(code Code, at place, p jsontext.Pointer) {
	c.diags = append(c.diags, Diagnostic{Code: code, Line: at.line, Message: at.message, Pointer: string(p)})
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

// owners checks the characters and worlds of the document at, the story or a
// session's header: their IDs and those of their locations, entries and
// variables (Format 2.3), their references, and their variables' initial
// values.
func (c *checker) owners(at place, characters []Character, worlds []World) {
	for i := range characters {
		ch, p := &characters[i], ptr("", "characters", i)
		c.unique(c.seenOwners, ch.ID, at, ptr(p, "id"))
		c.ownIDs(at, p, ch.Entries, ch.Variables)
		for j, exchange := range ch.Examples {
			for k, l := range exchange {
				if l.Speaker != "" && l.Speaker != "char" && l.Speaker != "player" && c.characters[l.Speaker] == nil {
					c.report(CodeUnknownCharacter, at, ptr(p, "examples", j, k, "speaker"))
				}
			}
		}
		c.entries(at, p, ch.Entries)
		c.initials(at, p, ch.Variables)
	}
	for i := range worlds {
		w, p := &worlds[i], ptr("", "worlds", i)
		c.unique(c.seenOwners, w.ID, at, ptr(p, "id"))
		for j, l := range w.Locations {
			c.unique(c.seenLocations, l.ID, at, ptr(p, "locations", j, "id"))
		}
		c.ownIDs(at, p, w.Entries, w.Variables)
		c.entries(at, p, w.Entries)
		c.initials(at, p, w.Variables)
	}
	c.parents(at)
}

// scenarios checks the story's scenarios: their IDs and those of their
// entries, variables and openings, what they name, their variables' initial
// values, and the state keys and values of their openings as each is written.
// It checks the macros of each scenario and of the characters and worlds it
// has in use against its variables, and those of characters and worlds no
// scenario uses against none (Format 10.2).
func (c *checker) scenarios() {
	characters, worlds := &usage{named: map[string][]*Scenario{}}, &usage{named: map[string][]*Scenario{}}
	for i := range c.st.Scenarios {
		sc, p := &c.st.Scenarios[i], ptr("", "scenarios", i)
		c.unique(c.seenOwners, sc.ID, inStory, ptr(p, "id"))
		c.ownIDs(inStory, p, sc.Entries, sc.Variables)
		for j, v := range sc.Variables {
			// A scenario variable's full name would read as an owner's.
			if c.characters[v.ID] != nil || c.worlds[v.ID] != nil {
				c.report(CodeDuplicateID, inStory, ptr(p, "variables", j, "id"))
			}
		}
		// A scenario names each character and world once.
		cast, scenarioWorlds, openings := map[string]bool{}, map[string]bool{}, map[string]bool{}
		for j, m := range sc.Cast {
			c.unique(cast, m.Character, inStory, ptr(p, "cast", j, "character"))
			if m.Character != "" && c.characters[m.Character] == nil {
				c.report(CodeUnknownCharacter, inStory, ptr(p, "cast", j, "character"))
			}
		}
		if sc.Worlds != nil {
			for j, w := range *sc.Worlds {
				c.unique(scenarioWorlds, w, inStory, ptr(p, "worlds", j))
				scenarioWorlds[w] = true // "" too, which unique leaves out
				if c.worlds[w] == nil {
					c.report(CodeUnknownWorld, inStory, ptr(p, "worlds", j))
				}
			}
		}
		for j, o := range sc.Openings {
			c.unique(openings, o.ID, inStory, ptr(p, "openings", j, "id"))
			c.parts(inStory, ptr(p, "openings", j, "content"), o.Content)
		}
		c.entries(inStory, p, sc.Entries)
		c.initials(inStory, p, sc.Variables)
		c.openings(newScope(c.st, nil, i))

		in := []*Scenario{sc}
		c.text(inStory, ptr(p, "premise"), sc.Premise, in, sc.own())
		c.text(inStory, ptr(p, "briefing"), sc.Briefing, in, sc.own())
		for j, m := range sc.Cast {
			c.text(inStory, ptr(p, "cast", j, "notes"), m.Notes, in, sc.own())
		}
		c.ownerUses(inStory, p, sc.Entries, in, sc.own())
		for j, o := range sc.Openings {
			c.partUses(inStory, ptr(p, "openings", j, "content"), o.Content, in, sc.own())
		}

		if sc.Cast == nil {
			characters.every = addUse(characters.every, sc)
		}
		for id := range cast {
			characters.named[id] = addUse(characters.named[id], sc)
		}
		if sc.Worlds == nil {
			worlds.every = addUse(worlds.every, sc)
		}
		for id := range scenarioWorlds {
			worlds.named[id] = addUse(worlds.named[id], sc)
		}
	}
	// As newScope has it, an ID names the first object that has it, and no
	// character without an ID is in use.
	unused := []*Scenario{nil}
	for j := range c.st.Characters {
		ch, in := &c.st.Characters[j], unused
		if ch.ID != "" && c.characters[ch.ID] == ch {
			in = characters.of(ch.ID)
		}
		c.characterUses(inStory, ptr("", "characters", j), ch, in)
	}
	for j := range c.st.Worlds {
		w, in := &c.st.Worlds[j], unused
		if c.worlds[w.ID] == w {
			in = worlds.of(w.ID)
		}
		c.worldUses(inStory, ptr("", "worlds", j), w, in)
	}
}

// usage holds the scenarios that have each character, or each world, in use,
// so each text and condition is parsed once for them all. Those without
// variables declare the same, so a nil one, held first, stands for them all.
type usage struct {
	every []*Scenario // those that use every character, or every world
	named map[string][]*Scenario
}

func addUse(in []*Scenario, sc *Scenario) []*Scenario {
	if len(sc.Variables) > 0 {
		return append(in, sc)
	}
	if len(in) > 0 && in[0] == nil {
		return in
	}
	return slices.Insert(in, 0, nil)
}

// of returns the scenarios that use the character or world id: when there
// are none, a nil one (Format 10.2).
func (u *usage) of(id string) []*Scenario {
	if in := slices.Concat(u.every, u.named[id]); len(in) > 0 {
		return in
	}
	return []*Scenario{nil}
}

// session checks a session's header and messages, after its characters and
// worlds, against the story's scenario at index scenario, which it names.
func (c *checker) session(scenario int) {
	s, h := c.s, &c.s.Header
	// A session's character or world that takes a scenario variable's ID is
	// the session's to report, since the story is valid without it.
	for i, ch := range h.Characters {
		c.scenarioVariable(ch.ID, ptr("", "characters", i, "id"))
	}
	for i, w := range h.Worlds {
		c.scenarioVariable(w.ID, ptr("", "worlds", i, "id"))
	}
	// A person plays a header character or a cast member (Format 11.2).
	for j, p := range h.Players {
		player := slices.ContainsFunc(h.Characters, func(ch Character) bool { return ch.ID == p })
		if cast := c.st.Scenarios[scenario].Cast; cast != nil {
			player = player || slices.ContainsFunc(cast, func(m CastMember) bool { return m.Character == p })
		} else {
			player = player || slices.ContainsFunc(c.st.Characters, func(ch Character) bool { return ch.ID == p })
		}
		if !player {
			c.report(CodeInvalidPlayer, inHeader, ptr("", "players", j))
		}
	}
	ids := map[string]bool{}
	for j := range s.Messages {
		m := &s.Messages[j]
		at := inMessage(j, m)
		// A parent is on an earlier line (Format 11.1).
		if m.Parent != "" && !ids[m.Parent] {
			c.report(CodeUnknownMessage, at, "/parent")
		}
		c.unique(ids, m.ID, at, "/id")
		if m.Char != "" && c.characters[m.Char] == nil {
			c.report(CodeUnknownCharacter, at, "/char")
		}
		c.parts(at, "/content", m.Content)
		c.ownIDs(at, "", m.Entries, nil)
		c.entries(at, "", m.Entries)
	}
	if h.Head != "" && !ids[h.Head] {
		c.report(CodeUnknownMessage, inHeader, "/head")
	}
	scope := newScope(c.st, s, scenario)
	c.messages(scope)

	// A session's characters, worlds and entries are checked against its
	// scenario, and so are roots made from its openings, where own means
	// state. A session entry has no own (Format 8.2).
	in := []*Scenario{scope.scenario}
	for i := range h.Characters {
		c.characterUses(inHeader, ptr("", "characters", i), &h.Characters[i], in)
	}
	for i := range h.Worlds {
		c.worldUses(inHeader, ptr("", "worlds", i), &h.Worlds[i], in)
	}
	for i := range s.Messages {
		m := &s.Messages[i]
		c.ownerUses(inMessage(i, m), "", m.Entries, in, ownVars{})
		if m.Parent == "" && m.Opening != "" {
			c.partUses(inMessage(i, m), "/content", m.Content, in, scope.scenario.own())
		}
	}
}

// characterUses checks the macros in a character's texts, and its entries'
// conditions, owned by it, against the variables of the scenarios in.
func (c *checker) characterUses(at place, p jsontext.Pointer, ch *Character, in []*Scenario) {
	c.text(at, ptr(p, "description"), ch.Description, in, ch.own())
	c.text(at, ptr(p, "summary"), ch.Summary, in, ch.own())
	for i, exchange := range ch.Examples {
		for j, l := range exchange {
			c.text(at, ptr(p, "examples", i, j, "text"), l.Text, in, ch.own())
		}
	}
	c.ownerUses(at, p, ch.Entries, in, ch.own())
}

// worldUses checks the macros in a world's texts, and its entries'
// conditions, owned by it, against the variables of the scenarios in.
func (c *checker) worldUses(at place, p jsontext.Pointer, w *World, in []*Scenario) {
	c.text(at, ptr(p, "description"), w.Description, in, w.own())
	for i, l := range w.Locations {
		c.text(at, ptr(p, "locations", i, "description"), l.Description, in, w.own())
	}
	c.ownerUses(at, p, w.Entries, in, w.own())
}

// ownerUses checks the macros in the texts of an owner's entries and the
// descriptions of its variables, own, and its entries' conditions.
func (c *checker) ownerUses(at place, p jsontext.Pointer, entries []Entry, in []*Scenario, own ownVars) {
	for i, e := range entries {
		c.text(at, ptr(p, "entries", i, "text"), e.Text, in, own)
		c.condition(at, ptr(p, "entries", i, "when"), e.When, in, own)
	}
	for i, v := range own.list() {
		c.text(at, ptr(p, "variables", i, "description"), v.Description, in, own)
	}
}

// partUses checks the macros in the text and alt of the parts at p.
func (c *checker) partUses(at place, p jsontext.Pointer, parts []Part, in []*Scenario, own ownVars) {
	for i, part := range parts {
		c.text(at, ptr(p, i, "text"), part.Text, in, own)
		c.text(at, ptr(p, i, "alt"), part.Alt, in, own)
	}
}

// condition checks a condition, with own the variables own names in it,
// against the variables of each scenario of in, when it isn't nil, and those
// of every character and world (Format 10.2): a condition that doesn't compile
// is CEL_ERROR.
func (c *checker) condition(at place, p jsontext.Pointer, expr string, in []*Scenario, own ownVars) {
	if expr == "" {
		return
	}
	parsed, err := condition.Parse(expr)
	for i := 0; err == nil && i < len(in); i++ {
		var env *condition.Env
		if env, err = c.env(in[i], own); err == nil {
			_, err = env.Compile(parsed)
		}
	}
	if err != nil {
		c.report(CodeCELError, at, p)
	}
}

// env returns the environment of the conditions of the owner whose variables
// are own, against scenario's variables, made once per scenario and owner
// while the names stay the same.
func (c *checker) env(scenario *Scenario, own ownVars) (*condition.Env, error) {
	type key struct {
		scenario    *Scenario
		own         ownVars
		withSession bool
	}
	k := key{scenario, own, c.s != nil}
	if e, ok := c.envs[k]; ok {
		return e, nil
	}
	base, ok := c.envs[key{scenario, ownVars{}, c.s != nil}]
	if !ok {
		var err error
		if base, err = condition.NewEnv(declarations(scenario, c.names)); err != nil {
			return nil, err
		}
		c.envs[key{scenario, ownVars{}, c.s != nil}] = base
	}
	if len(own.list()) == 0 {
		return base, nil
	}
	e, err := base.With(ownDeclarations(own))
	if err != nil {
		return nil, err
	}
	c.envs[k] = e
	return e, nil
}

// text checks the macros in a text where they resolve, at p: each is a macro,
// and names a declared variable, as Format 10.2 counts declarations with the
// variables of each scenario of in, when it isn't nil (Format 9, 15.3).
func (c *checker) text(at place, p jsontext.Pointer, text string, in []*Scenario, own ownVars) {
	tokens, unknown := macro.Parse(text)
	for _, t := range tokens {
		if t.Kind == macro.State || t.Kind == macro.Own {
			unknown = unknown || slices.ContainsFunc(in, func(sc *Scenario) bool {
				_, _, _, ok := c.declared(sc, own, t.Kind == macro.Own, t.Path)
				return !ok
			})
		}
	}
	if unknown {
		c.report(CodeUnknownMacro, at, p)
	}
}

// scenarioVariable reports a session's character or world, at p, that takes a
// scenario variable's ID (Format 2.3).
func (c *checker) scenarioVariable(id string, p jsontext.Pointer) {
	for _, sc := range c.st.Scenarios {
		if slices.ContainsFunc(sc.Variables, func(v Variable) bool { return v.ID == id }) {
			c.report(CodeDuplicateID, inHeader, p)
			return
		}
	}
}

// unique records id as seen, reporting it when it was already. A missing ID
// is the schema's to report.
func (c *checker) unique(seen map[string]bool, id string, at place, p jsontext.Pointer) {
	if id == "" {
		return
	}
	if seen[id] {
		c.report(CodeDuplicateID, at, p)
	}
	seen[id] = true
}

// ownIDs checks the IDs of one owner's entries, and of its variables. An
// entry and a variable may share an ID.
func (c *checker) ownIDs(at place, p jsontext.Pointer, entries []Entry, variables []Variable) {
	seen := map[string]bool{}
	for i, e := range entries {
		c.unique(seen, e.ID, at, ptr(p, "entries", i, "id"))
	}
	seen = map[string]bool{}
	for i, v := range variables {
		c.unique(seen, v.ID, at, ptr(p, "variables", i, "id"))
	}
}

// entries checks the knownBy and keywords of the entries of the owner at p:
// a regex keyword that isn't valid is REGEX_ERROR (Format 14).
func (c *checker) entries(at place, p jsontext.Pointer, entries []Entry) {
	for i, e := range entries {
		c.knownBy(at, ptr(p, "entries", i, "knownBy"), e.KnownBy)
		for j, k := range e.Keywords {
			if _, err := keywords.Compile(k); err != nil {
				c.report(CodeRegexError, at, ptr(p, "entries", i, "keywords", j))
			}
		}
	}
}

// parts checks the speakers and knownBy of the parts at p.
func (c *checker) parts(at place, p jsontext.Pointer, parts []Part) {
	for i, part := range parts {
		if part.Speaker != "" && c.characters[part.Speaker] == nil {
			c.report(CodeUnknownCharacter, at, ptr(p, i, "speaker"))
		}
		c.knownBy(at, ptr(p, i, "knownBy"), part.KnownBy)
	}
}

func (c *checker) knownBy(at place, p jsontext.Pointer, ids []string) {
	for i, id := range ids {
		if id != "narrator" && c.characters[id] == nil {
			c.report(CodeUnknownCharacter, at, ptr(p, i))
		}
	}
}

// parents checks that every location of the document at, the story or a
// session's header, has a parent that names a location, without cycles. A
// cycle is reported at the parent of each location on it. A session's
// locations may name the story's, but not the other way around.
func (c *checker) parents(at place) {
	type location struct {
		at     place
		p      jsontext.Pointer // its parent's
		parent string
	}
	var locs []location
	index := map[string]int{} // the first location of each ID
	add := func(at place, worlds []World) {
		for i, w := range worlds {
			for j, l := range w.Locations {
				if _, ok := index[l.ID]; !ok {
					index[l.ID] = len(locs)
				}
				locs = append(locs, location{at, ptr("", "worlds", i, "locations", j, "parent"), l.Parent})
			}
		}
	}
	add(inStory, c.st.Worlds)
	if at == inHeader {
		add(inHeader, c.s.Header.Worlds)
	}
	report := func(l location) {
		if l.at == at {
			c.report(CodeUnknownLocation, l.at, l.p)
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
				report(locs[i])
				i = -1
			default:
				i = next
			}
		}
		if i >= 0 && state[i] == walking {
			for _, j := range path[slices.Index(path, i):] {
				report(locs[j])
			}
		}
		for _, j := range path {
			state[j] = done
		}
	}
}

// initials checks the initial values of the variables of the owner at p
// (Format 8.1, 8.3, 8.5).
func (c *checker) initials(at place, p jsontext.Pointer, vars []Variable) {
	for i := range vars {
		c.initial(at, ptr(p, "variables", i), &vars[i])
	}
}

// initial checks one variable's initial value. A keyed variable's may be an
// object of values by key, where "*" gives every other key's (Format 8.3).
// Its members for keys the variable doesn't have are ignored, except that one
// of a "cast" variable that names no character is UNKNOWN_CHARACTER. Which
// characters are in the cast depends on the scenario, so a member that names
// any character is checked.
func (c *checker) initial(at place, p jsontext.Pointer, v *Variable) {
	if v.Initial == nil {
		return
	}
	p = ptr(p, "initial")
	values := index(v.Values)
	if !v.Per.keyed() || v.Initial.Kind() != '{' {
		if !validValue(v, values, v.Initial) {
			c.report(CodeInvalidValue, at, p)
		}
		return
	}
	var members map[string]jsontext.Value
	if err := json.Unmarshal(v.Initial, &members); err != nil {
		panic(err) // an object that read without UNREADABLE
	}
	keys := index(v.Per.List)
	for k, val := range members {
		_, listed := keys[k]
		switch {
		case k == "*":
		case v.Per.Cast && c.characters[k] == nil:
			c.report(CodeUnknownCharacter, at, ptr(p, k))
			continue
		case keys != nil && !listed:
			continue
		}
		if !validValue(v, values, val) {
			c.report(CodeInvalidValue, at, ptr(p, k))
		}
	}
}

// openings checks the state keys and values of the openings of sc's scenario.
func (c *checker) openings(sc *scope) {
	initial := sc.initial()
	for j, o := range sc.scenario.Openings {
		p := ptr("", "scenarios", sc.index, "openings", j, "set")
		c.set(inStory, p, o.Set, sc.openingVariable)
		c.mapLimit(sc, inStory, p, o.Set, sc.apply(initial.clone(), o.Set, nil, map[string]bool{}))
	}
}

// mapLimit reports the state keys of set that write to a "*" map in over,
// which a change left with more than maxSetMembers keys (Format 8.5, 14).
func (c *checker) mapLimit(sc *scope, at place, p jsontext.Pointer, set map[string]jsontext.Value, over map[string]bool) {
	for key := range set {
		if b, _, ok := sc.variable(key); ok && over[b.name] {
			c.report(CodeInvalidValue, at, ptr(p, key))
		}
	}
}

// messages runs the checks of a session's messages that depend on what its
// scenario has in use, sc: the state keys and values of changes, the openings
// roots name, and the entries messages record as activated.
func (c *checker) messages(sc *scope) {
	msgs := c.s.Messages
	for i := range msgs {
		m := &msgs[i]
		if m.Parent == "" && m.Opening != "" && !sc.openings[m.Opening] {
			c.report(CodeUnknownOpening, inMessage(i, m), "/opening")
		}
		for j, ch := range m.Changes {
			c.set(inMessage(i, m), ptr("", "changes", j, "set"), ch.Set, sc.variable)
		}
	}
	// The state along each path, for the "*" map limit. Each message's
	// changes are undone on the way back up.
	s, owned := sc.initial(), map[string]bool{}
	undo := make([][]edit, len(msgs))
	// Session entries apply from the message that adds them onward on its
	// path, the latest per ID, and disabled removes one (Format 11.3).
	disabled := map[string][]bool{}         // per ID, each entry adding it on the path
	entries := map[string]map[string]bool{} // the IDs of entries, by owner
	walkPaths(msgs, func(i int) {
		m := &msgs[i]
		for j, ch := range m.Changes {
			over := sc.apply(s, ch.Set, &undo[i], owned)
			c.mapLimit(sc, inMessage(i, m), ptr("", "changes", j, "set"), ch.Set, over)
		}
		// activated names the entries in use at the message's evaluation
		// point, its parent, so before its own entries apply (Format 11.4).
		for j, ref := range m.Activated {
			owner, id, _ := strings.Cut(ref, "/")
			ids := entries[owner]
			if ids == nil {
				if ids = sc.entryIDs(owner); ids != nil {
					entries[owner] = ids
				}
			}
			found := ids[id]
			if owner == "session" {
				d := disabled[id]
				found = len(d) > 0 && !d[len(d)-1]
			}
			if !found {
				c.report(CodeUnknownEntry, inMessage(i, m), ptr("", "activated", j))
			}
		}
		for _, e := range m.Entries {
			disabled[e.ID] = append(disabled[e.ID], e.Disabled)
		}
	}, func(i int) {
		s.revert(undo[i])
		undo[i] = nil
		for _, e := range msgs[i].Entries {
			disabled[e.ID] = disabled[e.ID][:len(disabled[e.ID])-1]
		}
	})
}

// set checks the state keys and values of an opening's set or a recorded
// change, at p, with variable resolving its state keys (Format 8.5). Unknown
// locations and characters in values are only UNKNOWN_LOCATION and
// UNKNOWN_CHARACTER (Format 15.3).
func (c *checker) set(at place, p jsontext.Pointer, set map[string]jsontext.Value, variable func(string) (*binding, string, bool)) {
	for key, val := range set {
		kp := ptr(p, key)
		switch key {
		case "scene.location":
			var loc string
			if json.Unmarshal(val, &loc) != nil {
				c.report(CodeInvalidValue, at, kp)
			} else if loc != "" && c.locations[loc] == nil {
				c.report(CodeUnknownLocation, at, kp)
			}
		case "scene.present":
			var present []string
			if json.Unmarshal(val, &present) != nil {
				c.report(CodeInvalidValue, at, kp)
				continue
			}
			for i, id := range present {
				if c.characters[id] == nil {
					c.report(CodeUnknownCharacter, at, ptr(kp, i))
				}
			}
		default:
			b, _, ok := variable(key)
			switch {
			case !ok:
				c.report(CodeUnknownStateKey, at, kp)
			case !validValue(b.v, b.values, val):
				c.report(CodeInvalidValue, at, kp)
			}
		}
	}
}

// rules reports the state keys of ch that break their variable's by or oneWay,
// judged against s, the state before ch, and adds the moves of a change by
// "model" to steps (Format 8.1).
func (c *checker) rules(sc *scope, s *state, p jsontext.Pointer, ch *Change, steps map[string]*step) {
	if ch.By == "opening" {
		return
	}
	for key, raw := range ch.Set {
		b, k, ok := sc.variable(key)
		if !ok {
			continue
		}
		v := b.v
		if !slices.Contains(v.By, ch.By) {
			c.report(CodeBy, place{}, ptr(p, key))
		}
		x, ok := value(v, b.values, raw)
		if !ok {
			continue
		}
		old := s.value(b, k)
		if v.OneWay && backward(b, old, x) {
			c.report(CodeOneWay, place{}, ptr(p, key))
		}
		if v.Type == "int" && v.MaxStep > 0 && ch.By == "model" {
			sp := steps[key]
			if sp == nil {
				sp = &step{max: v.MaxStep}
				steps[key] = sp
			}
			sp.moved.Add(&sp.moved, big.NewInt(x.(int64)-old.(int64)))
			sp.at = p
		}
	}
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
