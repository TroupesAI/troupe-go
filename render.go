package troupe

import (
	"bytes"
	"cmp"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/TroupesAI/troupe-go/internal/macro"
)

// Render resolves macros in author text other than entries and openings
// (Format 9). Give the qualified owner as in ActiveEntry and a character ID,
// "narrator" or "" for no recipient. For cast notes pass the member's ID
// as recipient. A character's own text always uses that character.
func (s State) Render(text, owner, recipient string) string {
	c := renderContext{s, owner, recipient}
	result, _ := c.render(text, nil, false)
	return result
}

// RenderEntry resolves the entry for this recipient (Format 7.2, 9).
// Supply draws for random options. Entries added by messages stay literal.
func (p *Point) RenderEntry(a ActiveEntry, draws Draws) string {
	c := renderContext{p.State(), a.Owner, p.recipient}
	var occurrence uint64
	result, _ := c.render(a.Entry.Text, func(n int) int {
		occurrence++
		return draws.Random(p.play.drawKey(p.state, a.Ref(), "", occurrence), n)
	}, false)
	return result
}

type renderContext struct {
	state            State
	owner, recipient string
}

func (c renderContext) render(text string, draw func(int) int, opening bool) (string, bool) {
	if c.owner == "session" || !strings.Contains(text, "{{") && !strings.Contains(text, `\`) {
		return text, true
	}
	tokens, invalid := macro.Parse(text)
	if invalid {
		return text, false
	}
	if char, ok := strings.CutPrefix(c.owner, "characters/"); ok {
		c.recipient = char
	}
	// Each substitution, including a whole option, fits or is omitted.
	// Give up on a large map as soon as it exceeds the remaining budget
	// and skip repeats that can't fit either (Format 9).
	out := expansion{remaining: 20000}
	skipped := map[string]int{}
	complete := true
	for _, t := range tokens {
		if t.Kind == macro.Text {
			_, _ = out.WriteString(t.Text)
			continue
		}
		start, left := out.Len(), out.remaining
		if t.Kind == macro.Random {
			if draw == nil {
				return text, false
			}
			option := t.Options[draw(len(t.Options))]
			for _, inner := range option {
				if !c.append(&out, inner, skipped) {
					break
				}
			}
		} else {
			c.append(&out, t, skipped)
		}
		if out.remaining < 0 {
			if opening {
				return "", false
			}
			out.Truncate(start)
			out.remaining = left
			complete = false
		}
	}
	return out.String(), complete
}

type expansion struct {
	bytes.Buffer
	remaining int
}

func (e *expansion) put(text string) bool {
	e.remaining -= utf8.RuneCountInString(text)
	if e.remaining < 0 {
		return false
	}
	_, _ = e.WriteString(text)
	return true
}

func (c renderContext) append(out *expansion, t macro.Token, skipped map[string]int) bool {
	left := out.remaining
	if limit, ok := skipped[t.Text]; ok && left <= limit {
		out.remaining = -1
		return false
	}
	ok := c.write(out, t)
	if !ok {
		// A later substitution can have more room if this one was
		// inside a random option that gets omitted.
		skipped[t.Text] = left
	}
	return ok
}

func (c renderContext) write(out *expansion, t macro.Token) bool {
	s := c.state
	switch t.Kind {
	case macro.Char:
		if c.recipient == narrator {
			return out.put(s.scope.narratorName())
		}
		if c.recipient != "" {
			return out.put(s.CharacterName(c.recipient))
		}
	case macro.Player:
		if s.s.player != "" {
			return out.put(s.CharacterName(s.s.player))
		}
	case macro.Location:
		if l := s.scope.all.locations[s.s.location]; l != nil {
			return out.put(l.Name)
		}
		return out.put(s.s.location)
	case macro.Present, macro.Players:
		ids := s.s.present
		if t.Kind == macro.Players {
			ids = s.s.players
		}
		for i, id := range ids {
			if i > 0 && !out.put(", ") || !out.put(s.CharacterName(id)) {
				return false
			}
		}
		return true
	case macro.State:
		prefix := ""
		if t.Path[0] == "own" {
			prefix = strings.ReplaceAll(c.owner, "/", ".") + "."
		}
		b := s.scope.byName[fullName(t.Path, prefix)]
		if b == nil {
			return true
		}
		var x any
		if t.KeyAt != 0 || t.Computed != "" {
			x = s.lookup(b, t.Key, t.Computed, characterID(c.recipient))
		} else {
			x, _ = s.s.get(s.scope, b.name)
		}
		return s.renderValue(out, b.v, x)
	}
	return out.put(t.Text)
}

// Escape quotes text so that resolving macros preserves it literally
// (Format 9).
func Escape(text string) string {
	return escaper.Replace(text)
}

var escaper = strings.NewReplacer(`\`, `\\`, "{{", `\{{`)

// RenderValue shows a variable value as a macro would (Format 9), including
// unrevealed character names. x is a value from State.Get or a set member.
func (s State) RenderValue(v *Variable, x any) string {
	out := expansion{remaining: math.MaxInt}
	s.renderValue(&out, v, x)
	return out.String()
}

// RenderKey shows a cast key as a character name and an inventory key as
// written (Format 9).
func (s State) RenderKey(v *Variable, key string) string {
	if v.Per == "cast" {
		return s.CharacterName(key)
	}
	return key
}

func (s State) renderValue(out *expansion, v *Variable, x any) bool {
	switch x := x.(type) {
	case bool:
		return out.put(s.word(v, strconv.FormatBool(x)))
	case int64:
		return out.put(strconv.FormatInt(x, 10))
	case string:
		return out.put(s.word(v, x))
	case []string:
		for i, item := range x {
			if i > 0 && !out.put(", ") || !out.put(s.word(v, item)) {
				return false
			}
		}
	case map[string]any:
		keys := s.s.cast
		if v.Per == "*" {
			keys = slices.Sorted(maps.Keys(x))
		}
		for i, key := range keys {
			if i > 0 && !out.put(", ") || !out.put(s.RenderKey(v, key)) || !out.put(": ") || !s.renderValue(out, v, x[key]) {
				return false
			}
		}
	}
	return true
}

func (s State) word(v *Variable, text string) string {
	if label, ok := v.Labels[text]; ok && (v.Values == nil || slices.Contains(v.Values, text)) {
		return label
	}
	if v.Type == "character" {
		return s.CharacterName(text)
	}
	return text
}

func (sc *scope) narratorName() string {
	return cmp.Or(sc.scenario.NarratorName, "the narrator")
}

func validMacros(text string, scenario *Scenario, n *names, own ownVars, allowRandom bool) bool {
	if !strings.Contains(text, "{{") {
		return true
	}
	tokens, invalid := macro.Parse(text)
	if invalid {
		return false
	}
	for t := range macro.All(tokens) {
		if t.Kind == macro.Random && !allowRandom || t.Kind == macro.State && declaredVariable(t.Path, scenario, n, own) == nil {
			return false
		}
	}
	return true
}
