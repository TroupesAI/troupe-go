package troupe

import (
	"cmp"
	"maps"
	"slices"
	"strings"
)

const narrator = "narrator"

// KnowsEntry reports whether char, or the narrator for "" or "narrator", knows
// e at this state, independent of applicability or activation. owner is the
// entry's qualified owner, such as "characters/kai" or "session" (Format 7.4).
func (s State) KnowsEntry(char, owner string, e *Entry) bool {
	if characterID(char) == "" || slices.Contains(e.KnownBy, char) {
		return true
	}
	id, character := strings.CutPrefix(owner, "characters/")
	if e.KnownBy == nil {
		return !character || char == id
	}
	if !e.KnownBy.everyone() {
		return false
	}
	return s.scope.all.characters[char] != nil && (!character || char == id || !s.unrevealed(id))
}

func (a Audience) everyone() bool {
	return len(a) == 1 && a[0] == "everyone"
}

// CharacterKnownBy returns the IDs that know a character's profile, examples
// or variables, including "narrator", in code point order (Format 7.4).
// An empty field means "profile".
func (s State) CharacterKnownBy(id, field string) []string {
	if field == "" || field == "profile" {
		if !s.s.joined[id] {
			return []string{narrator}
		}
		if !s.unrevealed(id) {
			return s.scope.everyone()
		}
	}
	out := []string{id, narrator}
	slices.Sort(out)
	return out
}

func (sc *scope) everyone() []string {
	out := append(slices.Collect(maps.Keys(sc.all.characters)), narrator)
	slices.Sort(out)
	return out
}

// KnownBy returns the IDs that know each part of m, including "narrator",
// in code point order. A hidden message has no audience. Otherwise the
// speaker and narrator always know the part, and knownBy replaces only
// witnesses, who default to those present after m (Format 11.4, 11.5).
func (pl *Play) KnownBy(before State, m *Message) [][]string {
	after := m.sceneList("scene.present", before.s.present)
	out := make([][]string, len(m.Content))
	for i, p := range m.Content {
		if flag(m.Hidden) {
			out[i] = []string{}
			continue
		}
		a := p.witnesses(after)
		var ids []string
		if a.everyone() {
			ids = slices.Collect(maps.Keys(pl.scope.all.characters))
		} else {
			ids = slices.Clone([]string(a))
		}
		ids = append(ids, narrator)
		if id := m.Speaker(&p); id != "" {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		out[i] = slices.Compact(ids)
	}
	return out
}

func (p *Part) witnesses(after []string) Audience {
	if p.KnownBy != nil {
		return p.KnownBy
	}
	return after
}

// Speaker returns the part's speaker ID, defaulting to the message's Char,
// or "" for narration (Format 11.1). Resolve the ID with State.CharacterName
// at this message.
func (m *Message) Speaker(part *Part) string {
	return characterID(cmp.Or(part.Speaker, m.Char))
}

func characterID(id string) string {
	if id == narrator {
		return ""
	}
	return id
}

func (pl *Play) knowsPart(char string, m *Message, part *Part, after []string) bool {
	if flag(m.Hidden) {
		return false
	}
	if characterID(char) == "" || char == m.Speaker(part) {
		return true
	}
	a := part.witnesses(after)
	return slices.Contains(a, char) || a.everyone() && pl.scope.all.characters[char] != nil
}
