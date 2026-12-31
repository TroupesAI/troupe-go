package troupe

import (
	"encoding/json/v2"
	"maps"
	"slices"
	"strings"
)

// state stores compatible writes, including those for keys not yet in use.
// Reading defaults from the binding avoids expanding a declaration once per
// cast member in every stored state (Format 8.6).
type state struct {
	location               string
	present, players, cast []string
	joined, appeared       map[string]bool
	values                 map[string]any
	opening                string

	round                                  int
	roundKey                               [32]byte
	replied                                bool
	lastAt, beforeTurnAt, turnAt, playerAt string
	player                                 string
	spoken                                 map[string]int
	speeches                               int

	entries *entryBatch
	dropped map[string]bool
}

// Appending to this path costs the same regardless of how many entries a
// parent holds. Only activation and storage need the current list.
type entryBatch struct {
	before  *entryBatch
	message string
	add     []Entry
	drop    []string
}

// One replay can update each map in place after its first copy. A fresh
// ownership for each path keeps the parent and siblings immutable.
type ownership struct {
	joined, appeared, values, spoken, dropped bool
}

func writable[V any](m *map[string]V, owned *bool) {
	if !*owned {
		*m = maps.Clone(*m)
		if *m == nil {
			*m = map[string]V{}
		}
		*owned = true
	}
}

func (s *state) clone() *state {
	c := *s
	return &c
}

func (sc *scope) initial() *state {
	s := &state{joined: map[string]bool{}, present: []string{}, players: []string{}}
	for _, m := range sc.members {
		id := m.Character
		if id == "" || flag(m.Player) || sc.all.characters[id] == nil || s.joined[id] {
			continue
		}
		s.joined[id] = true
		s.cast = append(s.cast, id)
		if !flag(m.Spoiler) {
			s.present = append(s.present, id)
		}
	}
	for _, b := range sc.bindings {
		v := b.v
		if v.Initial != nil {
			b.initial, _ = value(v, b.values, v.Initial)
		}
		if b.initial == nil {
			if v.Per == "*" {
				b.initial = map[string]any{}
			} else {
				b.initial = zero(v)
			}
		}
		if len(v.InitialFor) > 0 {
			b.initialFor = map[string]any{}
			for id, raw := range v.InitialFor {
				if x, ok := value(v, b.values, raw); ok {
					b.initialFor[id] = x
				}
			}
		}
	}
	return s
}

func (s *state) value(b *binding, k string) any {
	key := b.name
	if k != "" {
		key += "." + k
	}
	if x, ok := s.values[key]; ok {
		return x
	}
	if x, ok := b.initialFor[k]; ok {
		return x
	}
	return b.initial
}

func (s *state) get(sc *scope, name string) (any, bool) {
	b := sc.byName[name]
	if b == nil || !s.inUse(sc, b) {
		return nil, false
	}
	if b.v.Per != "cast" {
		return s.value(b, ""), true
	}
	m := make(map[string]any, len(s.cast))
	for _, id := range s.cast {
		m[id] = s.value(b, id)
	}
	return m, true
}

// Decode each list into a fresh slice. Reusing its backing array could
// change the scene on the parent and on other branches.
func (m *Message) sceneList(key string, before []string) []string {
	if raw := m.Set[key]; raw != nil {
		var ids []string
		if json.Unmarshal(raw, &ids) == nil {
			return ids
		}
	}
	return before
}

func (pl *Play) apply(s *state, m *Message, owned *ownership) {
	sc := pl.scope
	if m.Parent == "" {
		s.opening = m.Opening
	}
	for key, raw := range m.Set {
		switch key {
		case "scene.location":
			_ = json.Unmarshal(raw, &s.location)
		case "scene.present", "scene.players":
			// Join in player order first, regardless of map order (Format 11.2).
		default:
			b, _, ok := sc.openingVariable(key)
			if !ok {
				continue
			}
			if x, ok := decodeValue(b.v, b.values, raw, false); ok {
				writable(&s.values, &owned.values)
				s.values[key] = x
			}
		}
	}
	if m.Set["scene.players"] != nil {
		s.players = m.sceneList("scene.players", s.players)
		s.join(sc, s.players, true, owned)
	}
	if m.Set["scene.present"] != nil {
		s.present = m.sceneList("scene.present", s.present)
		s.join(sc, s.present, false, owned)
		for _, id := range s.present {
			if sc.all.characters[id] != nil && !s.appeared[id] {
				writable(&s.appeared, &owned.appeared)
				s.appeared[id] = true
			}
		}
	}
	round := s.round
	if len(m.Content) > 0 {
		s.content(m, owned)
	}
	// Root renders its opening before the caller assigns a message ID.
	if m.Parent == "" && m.ID != "" || s.round != round {
		pl.startRound(s, m.ID)
	}
	if m.Set["scene.players"] != nil {
		s.player = ""
		for _, id := range s.players {
			if s.player == "" || s.spoken[id] > s.spoken[s.player] {
				s.player = id
			}
		}
	}
	var drop []string
	for _, ref := range m.Drop {
		if id, ok := strings.CutPrefix(ref, "session/"); ok {
			if s.entries != nil {
				drop = append(drop, id)
			}
		} else if sc.entryRefs[ref] && !s.dropped[ref] {
			writable(&s.dropped, &owned.dropped)
			s.dropped[ref] = true
		}
	}
	if len(drop) > 0 || len(m.Entries) > 0 {
		s.entries = &entryBatch{s.entries, m.ID, m.Entries, drop}
	}
}

// Format 9, 10.1, 11.1. A player who leaves can still be the most recent
// speaker after rejoining, even if someone else spoke in the meantime.
func (s *state) content(m *Message, owned *ownership) {
	switch m.From {
	case "player":
		if s.round == 0 || s.replied {
			s.round++
			s.beforeTurnAt, s.turnAt = s.lastAt, m.At
			s.replied = false
		}
		s.playerAt = m.At
		if m.Char != "" {
			if s.speeches == 0 || s.spoken[m.Char] != s.speeches {
				writable(&s.spoken, &owned.spoken)
				s.speeches++
				s.spoken[m.Char] = s.speeches
			}
			if slices.Contains(s.players, m.Char) {
				s.player = m.Char
			}
		}
	case "model":
		s.replied = true
	}
	s.lastAt = m.At
}

// First find the message that last added each live entry. Then read only
// those additions, in order (Format 11.3). Walking forward bounds the map
// by the number of additions, even if millions of drops name absent entries.
func (s *state) sessionEntries() ([]Entry, map[string]string) {
	if s.entries == nil {
		return nil, nil
	}
	var path []*entryBatch
	for b := s.entries; b != nil; b = b.before {
		path = append(path, b)
	}
	at := map[string]string{}
	for _, b := range slices.Backward(path) {
		for _, id := range b.drop {
			delete(at, id)
		}
		for i := range b.add {
			at[b.add[i].ID] = b.message
		}
	}
	out := make([]Entry, 0, len(at))
	for _, b := range slices.Backward(path) {
		for i := range b.add {
			if id, ok := at[b.add[i].ID]; ok && id == b.message {
				out = append(out, b.add[i])
			}
		}
	}
	return out, at
}
