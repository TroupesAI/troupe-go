package troupe

import (
	"cmp"
	"slices"
	"strings"
)

// scope holds the definitions for a play. Its cast and the variables in
// use can differ on each path (Format 6.4).
type scope struct {
	all         *names
	scenario    *Scenario
	members     []CastMember
	order       map[string]int
	header      map[string]bool
	worlds      map[string]*World
	worldIDs    []string
	locations   []WorldLocation
	bindings    []*binding
	byName      map[string]*binding
	openingCast []string
	openingKeys map[string]bool // every character or seat ID, true for a seat
	entryRefs   map[string]bool
}

type binding struct {
	name, owner string
	v           *Variable
	values      map[string]int
	initial     any
	initialFor  map[string]any
}

type names struct {
	characters map[string]*Character
	worlds     map[string]*World
	locations  map[string]WorldLocation
}

func newNames(st *Story, s *Session) *names {
	n := &names{characters: map[string]*Character{}, worlds: map[string]*World{}, locations: map[string]WorldLocation{}}
	// Header definitions win, and replacing a world removes all its
	// locations before individual locations are matched (Format 11.2).
	if s != nil {
		n.add(s.Header.Characters, s.Header.Worlds)
	}
	n.add(st.Characters, st.Worlds)
	return n
}

func (n *names) add(characters []Character, worlds []World) {
	for i, c := range characters {
		if n.characters[c.ID] == nil {
			n.characters[c.ID] = &characters[i]
		}
	}
	replaced := func(l Location) bool { return n.locations[l.ID].Location != nil }
	for i := range worlds {
		w := &worlds[i]
		if n.worlds[w.ID] != nil {
			continue
		}
		if slices.ContainsFunc(w.Locations, replaced) {
			kept := *w
			kept.Locations = slices.DeleteFunc(slices.Clone(w.Locations), replaced)
			w = &kept
		}
		n.worlds[w.ID] = w
		for j, l := range w.Locations {
			if !replaced(l) {
				n.locations[l.ID] = WorldLocation{&w.Locations[j], w}
			}
		}
	}
}

func scenarioIndex(st *Story, id string) int {
	return slices.IndexFunc(st.Scenarios, func(sc Scenario) bool { return sc.ID == id })
}

func newScope(st *Story, s *Session, i int) *scope {
	sc := &scope{
		all:         newNames(st, s),
		order:       map[string]int{},
		header:      map[string]bool{},
		worlds:      map[string]*World{},
		byName:      map[string]*binding{},
		openingKeys: map[string]bool{},
	}
	if i < 0 {
		// With no scenario the cast starts empty and only header worlds
		// are in use (Format 11.6).
		sc.scenario = &Scenario{ID: s.Header.Scenario, Cast: []CastMember{}, Worlds: &[]string{}}
	} else {
		sc.scenario = &st.Scenarios[i]
	}
	sc.members = sc.scenario.Cast
	if sc.members == nil {
		sc.members = []CastMember{{Seat: "you"}}
		for _, c := range st.Characters {
			sc.members = append(sc.members, CastMember{Character: c.ID})
		}
	}
	for j, m := range sc.members {
		id := cmp.Or(m.Character, m.Seat)
		if _, ok := sc.order[id]; !ok && (m.Seat != "" || sc.all.characters[id] != nil) {
			sc.order[id] = j
			sc.addKey(id, m.Seat != "")
		}
	}
	for _, c := range st.Characters {
		sc.addKey(c.ID, false)
	}
	// A story can name a seat in any scenario (Format 15.3).
	for _, scenario := range st.Scenarios {
		if scenario.Cast == nil {
			sc.addKey("you", true)
		}
		for _, m := range scenario.Cast {
			sc.addKey(m.Seat, true)
		}
	}
	if s != nil {
		for _, c := range s.Header.Characters {
			sc.header[c.ID] = true
			sc.addKey(c.ID, false)
		}
	}
	sc.bind(sc.scenario.ID, sc.scenario.own())
	sc.locations = make([]WorldLocation, 0, len(sc.all.locations))
	addWorld := func(id string, inUse bool) {
		w := sc.all.worlds[id]
		if w == nil || sc.worlds[id] != nil {
			return
		}
		if inUse {
			sc.worldIDs = append(sc.worldIDs, id)
			sc.worlds[id] = w
		}
		for _, l := range w.Locations {
			sc.locations = append(sc.locations, sc.all.locations[l.ID])
		}
		sc.bind(id, w.own())
	}
	if sc.scenario.Worlds != nil {
		for _, id := range *sc.scenario.Worlds {
			addWorld(id, true)
		}
	} else {
		for _, w := range st.Worlds {
			addWorld(w.ID, true)
		}
	}
	if s != nil {
		for _, w := range s.Header.Worlds {
			addWorld(w.ID, true)
		}
	}
	for _, w := range st.Worlds {
		addWorld(w.ID, false)
	}
	for _, id := range sc.openingCast {
		if c := sc.all.characters[id]; c != nil {
			sc.bind(id, c.own())
		}
	}
	return sc
}

func (sc *scope) addKey(id string, seat bool) {
	if _, ok := sc.openingKeys[id]; id != "" && !ok {
		sc.openingKeys[id] = seat
		sc.openingCast = append(sc.openingCast, id)
	}
}

func (sc *scope) bind(id string, own ownVars) {
	vars := own.list()
	for i := range vars {
		v := &vars[i]
		name := own.prefix + v.ID
		if sc.byName[name] == nil {
			b := &binding{name: name, owner: id, v: v, values: index(v.Values)}
			sc.bindings = append(sc.bindings, b)
			sc.byName[name] = b
		}
	}
}

// openingVariable accepts even a character or seat outside this cast
// (Format 8.5). An inventory is one state key.
func (sc *scope) openingVariable(key string) (*binding, string, bool) {
	if b := sc.byName[key]; b != nil {
		return b, "", b.v.Per != "cast"
	}
	name, k, _ := strings.CutLast(key, ".")
	b := sc.byName[name]
	_, known := sc.openingKeys[k]
	return b, k, b != nil && b.v.Per == "cast" && known
}

func (s State) variable(key string) (*binding, string, bool) {
	b, k, ok := s.scope.openingVariable(key)
	return b, k, ok && s.s.inUse(s.scope, b) && (k == "" || s.s.joined[k])
}

func (s *state) inUse(sc *scope, b *binding) bool {
	switch {
	case strings.HasPrefix(b.name, "characters."):
		return s.joined[b.owner]
	case strings.HasPrefix(b.name, "worlds."):
		return sc.worlds[b.owner] != nil
	default:
		return true
	}
}

type ownVars struct {
	vars   *[]Variable
	prefix string
}

func (o ownVars) list() []Variable {
	if o.vars == nil {
		return nil
	}
	return *o.vars
}

func (sc *Scenario) own() ownVars { return ownVars{&sc.Variables, "state."} }
func (c *Character) own() ownVars { return ownVars{&c.Variables, "characters." + c.ID + "."} }
func (w *World) own() ownVars     { return ownVars{&w.Variables, "worlds." + w.ID + "."} }

func variableOf(vars []Variable, id string) *Variable {
	i := slices.IndexFunc(vars, func(v Variable) bool { return v.ID == id })
	if i < 0 {
		return nil
	}
	return &vars[i]
}
