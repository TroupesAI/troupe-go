package troupe

import (
	"errors"
	"iter"
	"slices"
)

// Play is one scenario as played in a session or on its own. Methods that
// take a State take one this play gave. To apply a message, pass its parent's
// state, or Initial for a root.
type Play struct {
	// Revision supplies caller-owned revisions for in-place edits (Format 7.2).
	// An empty entry reference asks for the message's revision. For an entry,
	// message is the ID of the message that added it, or "" for a definition
	// in the story or header. Nil gives revision zero throughout.
	//
	// Give each edited or replaced item a fresh revision, even with identical
	// content. Replacing a message replaces its entries too. Editing only
	// its text leaves their revisions alone. For an entry-only edit, change
	// just that entry's revision.
	//
	// Set Revision before use. Rebuild stored states from an edited message
	// onward on its descendant paths.
	Revision func(message, entryRef string) uint64

	scope    *scope
	messages []Message
	index    map[string]int
	initial  *state
}

// NewPlay returns a play of s with st. The session can stand alone when st
// is nil or its scenario is missing (Format 11.6). With no session, NewPlay
// uses the story's first scenario and fails if there is none.
//
// Documents must conform for results to have a defined meaning (Format 15.1).
func NewPlay(st *Story, s *Session) (*Play, error) {
	if st == nil {
		st = &Story{}
	}
	if s == nil {
		if len(st.Scenarios) == 0 {
			return nil, errors.New("troupe: the story has no scenario")
		}
		return newPlay(newScope(st, nil, 0), nil), nil
	}
	return newPlay(newScope(st, s, scenarioIndex(st, s.Header.Scenario)), s.Messages), nil
}

// NewScenarioPlay returns a play of the named scenario without a session.
// It fails when st has no such scenario.
func NewScenarioPlay(st *Story, scenario string) (*Play, error) {
	i := scenarioIndex(st, scenario)
	if i < 0 {
		return nil, errors.New("troupe: the story has no scenario " + scenario)
	}
	return newPlay(newScope(st, nil, i), nil), nil
}

func newPlay(sc *scope, messages []Message) *Play {
	pl := &Play{scope: sc, messages: messages, index: make(map[string]int, len(messages)), initial: sc.initial()}
	// Index only definitions that can be dropped. Retaining arbitrary
	// references in each state would let a session with no entries fill
	// memory with drops of missing ones (Format 11.3, 11.6).
	sc.entryRefs = map[string]bool{}
	add := func(owner string, entries []Entry) {
		for i := range entries {
			sc.entryRefs[owner+"/"+entries[i].ID] = true
		}
	}
	add("scenarios/"+sc.scenario.ID, sc.scenario.Entries)
	for _, w := range sc.worlds {
		add("worlds/"+w.ID, w.Entries)
	}
	for _, c := range sc.all.characters {
		add("characters/"+c.ID, c.Entries)
	}
	for j := range messages {
		id := messages[j].ID
		if _, ok := pl.index[id]; !ok && id != "" {
			pl.index[id] = j
		}
	}
	return pl
}

// Initial returns the starting state with no players (Format 8.6).
func (pl *Play) Initial() State {
	return State{pl.scope, pl.initial}
}

// Apply returns the state after m on its path, leaving before unchanged.
// Applying each message to its parent's state gives the same result as
// StateAt without replaying the path (Format 8.6).
func (pl *Play) Apply(before State, m *Message) State {
	s := before.s.clone()
	pl.apply(s, m, &ownership{})
	return State{pl.scope, s}
}

// StateAt returns the state at the session's message with the ID id, after
// the writes on its path including that message (Format 8.6).
func (pl *Play) StateAt(id string) (State, error) {
	i, ok := pl.index[id]
	if !ok {
		return State{}, errors.New("troupe: no message " + id)
	}
	// Most parents are on the previous line. Keep one slice for each
	// contiguous stretch, so a long linear chat needs no path-sized stack.
	var path [][]Message
	for {
		end := i + 1
		for i > 0 && pl.messages[i].Parent != "" && pl.messages[i].Parent == pl.messages[i-1].ID {
			i--
		}
		path = append(path, pl.messages[i:end])
		parent, ok := pl.index[pl.messages[i].Parent]
		if !ok || parent >= i {
			break
		}
		i = parent
	}
	s, owned := pl.initial.clone(), &ownership{}
	for _, run := range slices.Backward(path) {
		for i := range run {
			pl.apply(s, &run[i], owned)
		}
	}
	return State{pl.scope, s}, nil
}

// State is the state at a point of a play (Format 8.6). The zero State holds
// nothing.
type State struct {
	scope *scope
	s     *state
}

// Get returns the value at a state key (Format 8.5) and whether the key is
// in use. Values are bool, int64, string, []string for sets and scene lists,
// and map[string]any for whole inventories. A "cast" key includes the member
// ID, as in "state.trust.kai".
func (s State) Get(key string) (any, bool) {
	if s.s == nil {
		return nil, false
	}
	switch key {
	case "scene.location":
		return s.s.location, true
	case "scene.present":
		return slices.Clone(s.s.present), true
	case "scene.players":
		return slices.Clone(s.s.players), true
	}
	b, k, ok := s.variable(key)
	if !ok {
		return nil, false
	}
	return copyValue(s.s.value(b, k)), true
}

// All yields each state key in use, with its value as Get gives it. It visits
// the scene, scenario, worlds and characters in order, with each "cast"
// variable's keys in cast order.
func (s State) All() iter.Seq2[StateKey, any] {
	return func(yield func(StateKey, any) bool) {
		if s.s == nil {
			return
		}
		for _, key := range []string{"scene.location", "scene.present", "scene.players"} {
			x, _ := s.Get(key)
			if !yield(StateKey{Name: key}, x) {
				return
			}
		}
		for _, b := range s.scope.bindings {
			if s.s.inUse(s.scope, b) && !b.keys(s.s.cast, func(k StateKey) bool {
				return yield(k, copyValue(s.s.value(b, k.Key)))
			}) {
				return
			}
		}
	}
}

// WorldLocation pairs a location with the world that defines it. For
// l.Description, pass "worlds/"+l.World.ID to State.Render (Format 8.2, 9).
type WorldLocation struct {
	*Location
	World *World
}

// Locations yields every location after header replacements (Format 6.4,
// 11.2). It visits worlds in Play.Worlds order, then unused story worlds
// in story order, keeping each world's location order.
func (pl *Play) Locations() iter.Seq[WorldLocation] {
	return slices.Values(pl.scope.locations)
}

// Within returns the scene's location and its ancestors, innermost first,
// stopping before any unknown location or repeated ID (Format 10.1).
func (s State) Within() []WorldLocation {
	var out []WorldLocation
	for _, id := range s.within() {
		if l, ok := s.scope.all.locations[id]; ok {
			out = append(out, l)
		}
	}
	return out
}

// A header can close a cycle with a story's locations even though neither
// document has one. scene.within includes a final unknown ID (Format 10.1).
func (s State) within() []string {
	if s.s == nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for id := s.s.location; id != "" && !seen[id]; {
		seen[id] = true
		out = append(out, id)
		l, ok := s.scope.all.locations[id]
		if !ok {
			break
		}
		id = l.Parent
	}
	return out
}

func copyValue(x any) any {
	switch v := x.(type) {
	case []string:
		return slices.Clone(v)
	case map[string]any:
		m := make(map[string]any, len(v))
		for k, y := range v {
			m[k] = copyValue(y)
		}
		return m
	}
	return x
}
