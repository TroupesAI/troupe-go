package troupe

import (
	"cmp"
	"slices"
)

// Member is a character in the cast at a point in play (Format 6.1, 11.2).
type Member struct {
	Character *Character
	Seat      bool // fills a seat
	Player    bool // currently played by a person
	Notes     string
	Spoiler   bool // marked spoiler, whether or not revealed
}

// Cast returns the scenario's cast with the default applied, including seats
// and reserved roles (Format 6.1). State.Cast gives the members who have
// joined on a path.
func (pl *Play) Cast() []CastMember {
	return slices.Clone(pl.scope.members)
}

func (sc *scope) member(id string) CastMember {
	if i, ok := sc.order[id]; ok {
		return sc.members[i]
	}
	return CastMember{}
}

// Format 11.2. Seats keep their place in scenario order. Characters from
// outside it keep the order in which they joined.
func (s *state) join(sc *scope, ids []string, players bool, owned *ownership) {
	for _, id := range ids {
		if s.joined[id] || sc.all.characters[id] == nil || !players && flag(sc.member(id).Player) {
			continue
		}
		if !owned.joined {
			s.cast = slices.Clone(s.cast)
		}
		writable(&s.joined, &owned.joined)
		s.joined[id] = true
		if i, listed := sc.order[id]; listed {
			at := slices.IndexFunc(s.cast, func(other string) bool {
				j, ok := sc.order[other]
				return !ok || j > i
			})
			if at >= 0 {
				s.cast = slices.Insert(s.cast, at, id)
				continue
			}
		}
		s.cast = append(s.cast, id)
	}
}

// Cast returns the current cast in order, including offstage characters.
// Omit unrevealed spoilers from public lists (Format 7.4).
func (s State) Cast() []Member {
	if s.s == nil {
		return nil
	}
	out := make([]Member, len(s.s.cast))
	for i, id := range s.s.cast {
		m := s.scope.member(id)
		out[i] = Member{
			Character: s.scope.all.characters[id],
			Seat:      m.Seat != "",
			Player:    slices.Contains(s.s.players, id),
			Notes:     m.Notes,
			Spoiler:   flag(m.Spoiler),
		}
	}
	return out
}

// Spoilers returns cast members still unrevealed on this path, in cast
// order (Format 6.1).
func (s State) Spoilers() []string {
	if s.s == nil {
		return nil
	}
	var out []string
	for _, id := range s.s.cast {
		if s.unrevealed(id) {
			out = append(out, id)
		}
	}
	return out
}

func (s State) unrevealed(id string) bool {
	return flag(s.scope.member(id).Spoiler) && !s.s.appeared[id]
}

// CharacterName returns the character's name at this point on the path,
// or the ID for an unknown character, a vacant role or a header character
// that has yet to join (Format 11.2).
func (s State) CharacterName(id string) string {
	c := s.scope.all.characters[id]
	if c == nil || !s.s.joined[id] && (s.scope.header[id] || flag(s.scope.member(id).Player)) {
		return id
	}
	return c.Name
}

// Worlds returns the worlds in use, in order: the scenario's worlds, or every
// story world when its worlds is absent, then the session's. The header's
// definitions replace whole worlds and individual locations (Format 6.4, 11.2).
func (pl *Play) Worlds() []*World {
	out := make([]*World, len(pl.scope.worldIDs))
	for i, id := range pl.scope.worldIDs {
		out[i] = pl.scope.worlds[id]
	}
	return out
}

// Mode returns the scenario's mode, "characters" or "narrator" (Format 6.2).
func (pl *Play) Mode() string {
	return cmp.Or(pl.scope.scenario.Mode, "characters")
}

// NarratorName returns the scenario's narratorName, or "the narrator" (Format 6).
func (pl *Play) NarratorName() string {
	return pl.scope.narratorName()
}
