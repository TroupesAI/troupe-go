package troupe

import "slices"

// narrator stands for the narrator among the characters who know something
// (Format 7.4).
const narrator = "narrator"

// KnowsEntry reports whether the character with ID char, or the narrator
// when char is "", knows e (Format 7.4). Everyone knows an entry without
// knownBy. Otherwise only those listed know it, except that in narrator
// mode the narrator knows every entry.
//
// Knowledge is independent of whether e applies (Point.Applicable) or
// activates (Point.Active), even when e is disabled.
func (pl *Play) KnowsEntry(char string, e *Entry) bool {
	if e.KnownBy == nil {
		return true
	}
	if char == "" {
		return pl.Mode() == "narrator" || slices.Contains(e.KnownBy, narrator)
	}
	return slices.Contains(e.KnownBy, char)
}

// KnownBy returns who knows each part of message m (Format 7.4, 11.5): the IDs
// of the characters who know it, and "narrator" when the narrator does, in
// code point order. before is this play's state before m: its parent's, or
// the initial state for a root.
//
// A part is known by its speaker, by the characters present after m's changes
// and, unless m is a root, by those present before them: the witness rule. A
// part's knownBy replaces the rule with exactly the listed characters. The
// narrator knows a part unless its knownBy leaves the narrator out, and knows
// every part in narrator mode. Nobody knows a hidden message's parts (Format
// 11.4).
func (pl *Play) KnownBy(before State, m *Message) [][]string {
	return pl.knownBy(m, before.s.present, pl.Apply(before, m).s.present)
}

// knownBy returns who knows each part of m, given the characters present
// before and after it.
func (pl *Play) knownBy(m *Message, before, after []string) [][]string {
	out := make([][]string, len(m.Content))
	if m.Hidden {
		for i := range out {
			out[i] = []string{}
		}
		return out
	}
	for i, part := range m.Content {
		var ids []string
		if part.KnownBy != nil {
			ids = slices.Clone(part.KnownBy)
		} else {
			ids = append(ids, after...)
			if m.Parent != "" {
				ids = append(ids, before...)
			}
			if part.Speaker != "" {
				ids = append(ids, part.Speaker)
			}
			ids = append(ids, narrator)
		}
		if pl.scope.scenario.Mode == "narrator" {
			ids = append(ids, narrator)
		}
		slices.Sort(ids)
		out[i] = slices.Compact(ids)
	}
	return out
}
