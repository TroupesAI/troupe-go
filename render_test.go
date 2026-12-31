package troupe_test

import (
	"testing"

	"github.com/TroupesAI/troupe-go"
)

// Two entries with the same text have independent draws (Format 7.2).
func TestRenderEntryDraws(t *testing.T) {
	play, _ := readPlay(t, `{"troupe":"0.16","kind":"story","scenarios":[{"id":"s"}]}`)
	choices := []int{1, 0, 0}
	revisions := map[string]uint64{}
	play.Revision = func(_, ref string) uint64 { return revisions[ref] }
	draws := &fixtureDraws{random: func(n int) int {
		if len(choices) == 0 {
			t.Fatal("unexpected draw")
		}
		i := choices[0]
		choices = choices[1:]
		return i
	}}
	ctx := troupe.RenderContext{State: play.Initial(), Owner: "scenarios/s"}
	check := func(id, want string) {
		t.Helper()
		ctx.EntryID = id
		if got := play.Render("{{random::a::b}}", ctx, draws); got != want {
			t.Errorf("entry %s rendered %q, want %q", id, got, want)
		}
	}
	check("a", "b")
	check("b", "a")
	revisions["scenarios/s/a"]++
	check("b", "a")
	check("a", "a")
}

func TestEscape(t *testing.T) {
	play, _ := readPlay(t, `{"troupe":"0.16","kind":"story",
		"characters":[{"id":"a","name":"Ann","description":"Ann."}],"scenarios":[{"id":"s"}]}`)
	c := troupe.RenderContext{State: play.Initial(), Char: "a"}
	for _, text := range []string{`\`, `\\{{`, `{{char}}`, `{{{char}}`, `\{{char}}`, `{{random::x::y}}`, `a}}{\`} {
		if got := play.Render(troupe.Escape(text), c, nil); got != text {
			t.Errorf("Escape(%q) renders as %q", text, got)
		}
	}
}
