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

// RenderContext is where author text is rendered (Format 9).
type RenderContext struct {
	State State
	// Char is the recipient, or the cast member for cast notes. A
	// character's own text always uses that character.
	Char string
	// Narrator means the text is for the narrator. With neither Char nor
	// Narrator, no message is being written.
	Narrator bool
	// Owner is the qualified owner as ActiveEntry gives it.
	Owner string
	// EntryID distinguishes entries drawing random options in the same round.
	EntryID string
}

// Render resolves macros in author text (Format 9). Entry texts use
// draws to share choices across replies in a round. Text added by a
// message is literal, including entries owned by "session".
func (pl *Play) Render(text string, c RenderContext, draws *Draws) string {
	if c.Owner == "session" {
		return text
	}
	key := drawKey{round: c.State.s.roundID, ref: c.Owner + "/" + c.EntryID}
	index := 0
	result, _ := pl.render(text, c, func(n int) int {
		if draws.choices == nil {
			draws.choices = map[drawKey][]int{}
		}
		options := draws.choices[key]
		if index == len(options) {
			options = append(options, draws.Random(n))
			draws.choices[key] = options
		}
		index++
		return options[index-1]
	}, false)
	return result
}

func (pl *Play) render(text string, c RenderContext, draw func(int) int, opening bool) (string, bool) {
	if !strings.Contains(text, "{{") && !strings.Contains(text, `\`) {
		return text, true
	}
	tokens, invalid := macro.Parse(text)
	if invalid {
		return text, false
	}
	if char, ok := strings.CutPrefix(c.Owner, "characters/"); ok {
		c.Char = char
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

func (c RenderContext) append(out *expansion, t macro.Token, skipped map[string]int) bool {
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

func (c RenderContext) write(out *expansion, t macro.Token) bool {
	s := c.State
	switch t.Kind {
	case macro.Char:
		if c.Char != "" {
			return out.put(s.characterName(c.Char))
		}
		if c.Narrator {
			return out.put(s.scope.narratorName())
		}
	case macro.Player:
		if s.s.player != "" {
			return out.put(s.characterName(s.s.player))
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
			if i > 0 && !out.put(", ") || !out.put(s.characterName(id)) {
				return false
			}
		}
		return true
	case macro.State:
		prefix := ""
		if t.Path[0] == "own" {
			prefix = strings.ReplaceAll(c.Owner, "/", ".") + "."
		}
		b := s.scope.byName[fullName(t.Path, prefix)]
		if b == nil {
			return true
		}
		var x any
		if t.KeyAt != 0 || t.Computed != "" {
			x = s.lookup(b, t.Key, t.Computed, c.Char)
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
		return s.characterName(key)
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
		return s.characterName(text)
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
