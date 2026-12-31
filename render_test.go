package troupe_test

import (
	"testing"

	"github.com/TroupesAI/troupe-go"
)

// An option index valid for one entry can be out of range for another
// under the same owner (Format 7.2).
func TestRenderEntryDraws(t *testing.T) {
	play, _ := readPlay(t, `{"troupe":"0.16","kind":"story",
		"characters":[{"id":"kai","name":"Kai","description":"x"}],
		"scenarios":[{"id":"s","entries":[
			{"id":"a","text":"{{random::x::y::{{char}}}}"},
			{"id":"b","text":"{{random::p::q}}"},
			{"id":"c","text":"{{random::p::q}}"}]}]}`)
	choices := []int{2, 0, 1}
	draws := &fixtureDraws{random: func(n int) int {
		if len(choices) == 0 {
			t.Fatal("unexpected draw")
		}
		i := choices[0]
		choices = choices[1:]
		return i
	}}
	for _, tc := range []struct{ recipient, name string }{
		{"kai", "Kai"}, {"narrator", "the narrator"}, {"", "{{char}}"},
	} {
		p := play.PointAt(play.Initial(), nil, tc.recipient)
		active := p.Active(nil, nil)
		for i, want := range []string{tc.name, "p", "q"} {
			if got := p.RenderEntry(active[i], draws); got != want {
				t.Errorf("for %q, %s rendered %q, want %q", tc.recipient, active[i].Ref(), got, want)
			}
		}
	}
}

func TestEscape(t *testing.T) {
	play, _ := readPlay(t, `{"troupe":"0.16","kind":"story",
		"characters":[{"id":"a","name":"Ann","description":"Ann."}],"scenarios":[{"id":"s"}]}`)
	state := play.Initial()
	for _, text := range []string{`\`, `\\{{`, `{{char}}`, `{{{char}}`, `\{{char}}`, `{{random::x::y}}`, `a}}{\`} {
		if got := state.Render(troupe.Escape(text), "scenarios/s", "a"); got != text {
			t.Errorf("Escape(%q) renders as %q", text, got)
		}
	}
}
