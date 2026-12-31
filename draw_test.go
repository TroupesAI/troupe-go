package troupe_test

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/TroupesAI/troupe-go"
)

// Observe fresh requests, since two draws may give the same result.
func TestDrawRevisions(t *testing.T) {
	play, _ := readPlay(t, `{"troupe":"0.16","kind":"story","scenarios":[{"id":"s","entries":[
		{"id":"a","text":"{{random::x::y}}","chance":50},
		{"id":"b","text":"{{random::x::y}}","chance":50}]}]}`,
		`{"troupe":"0.16","kind":"session","id":"chat","scenario":"s"}`,
		`{"id":"r","from":"system","set":{"scene.location":"","scene.players":[],"scene.present":[]}}`,
		`{"id":"A","parent":"r","from":"player","content":[{"text":"A"}]}`,
		`{"id":"B","parent":"A","from":"player","content":[{"text":"B"}],"entries":[{"id":"a","text":"x","knownBy":"everyone","chance":50}]}`,
		`{"id":"m","parent":"B","from":"model","content":[{"text":"M"}],"entries":[{"id":"a","text":"x","knownBy":"everyone","chance":50}]}`,
		`{"id":"C","parent":"m","from":"player","content":[{"text":"C"}]}`,
		`{"id":"other","parent":"r","from":"player","content":[{"text":"A"}]}`)
	revisions := map[[2]string]uint64{}
	play.Revision = func(id, ref string) uint64 { return revisions[[2]string{id, ref}] }

	var chances, options []string
	var rendering string
	draws := &fixtureDraws{
		chance: func(ref string) float64 {
			chances = append(chances, ref)
			return 0
		},
		random: func(int) int {
			options = append(options, rendering)
			return 0
		},
	}
	request := func(state troupe.State) {
		chances, options = nil, nil
		point := play.PointAt(state, nil, "")
		for _, a := range point.Active(nil, draws) {
			rendering = a.Ref()
			play.Render(a.Entry.Text, troupe.RenderContext{Owner: a.Owner, EntryID: a.Entry.ID, State: state}, draws)
		}
	}
	check := func(id string, fresh ...string) {
		t.Helper()
		state, err := play.StateAt(id)
		if err != nil {
			t.Fatal(err)
		}
		request(state)
		if !slices.Equal(chances, fresh) {
			t.Errorf("at %s: new chances %v, want %v", id, chances, fresh)
		}
		want := slices.DeleteFunc(fresh, func(ref string) bool { return ref == "session/a" })
		if !slices.Equal(options, want) {
			t.Errorf("at %s: new options %v, want %v", id, options, want)
		}
	}
	const a, b, added = "scenarios/s/a", "scenarios/s/b", "session/a"
	check("r", a, b)
	check("A", a, b)
	check("B", added)
	check("m", added)
	check("C", a, b, added)
	check("other", a, b)

	revisions[[2]string{"B", ""}]++
	check("B")
	check("C")
	revisions[[2]string{"A", ""}]++
	check("r")
	check("other")
	check("A", a, b)
	check("B", added)
	check("m", added)
	check("C", a, b, added)
	check("C")

	for range 2 { // Identical replacements must not reuse an earlier draw.
		revisions[[2]string{"", a}]++
		check("C", a)
		check("m", a)
		revisions[[2]string{"m", added}]++
		check("C", added)
		check("m", added)
		// Replacing B under the same ID also replaces its addition.
		revisions[[2]string{"B", ""}]++
		revisions[[2]string{"B", added}]++
		check("B", added)
		check("m")
		check("C")
	}
	state, err := play.StateAt("C")
	if err != nil {
		t.Fatal(err)
	}
	data, err := state.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	restored, err := play.UnmarshalState(data)
	if err != nil {
		t.Fatal(err)
	}
	request(restored)
	if len(chances)+len(options) != 0 {
		t.Errorf("new draws after restoration: %v %v", chances, options)
	}
	revisions[[2]string{"r", ""}]++
	check("r", a, b)
	check("C", a, b, added)
}

func TestSeededWorkers(t *testing.T) {
	entries := []string{`{"id":"private","text":"x","knownBy":["narrator"],"chance":50}`}
	for i := range 32 {
		entries = append(entries, fmt.Sprintf(`{"id":"e%d","chance":50,"text":"{{random::x::y}} {{random::x::y}}"}`, i))
	}
	story := `{"troupe":"0.16","kind":"story","characters":[{"id":"kai","name":"Kai","description":"x"}],"scenarios":[{"id":"s","entries":[` + strings.Join(entries, ",") + `]}]}`
	first, s := readPlay(t, story,
		`{"troupe":"0.16","kind":"session","id":"chat","scenario":"s"}`,
		`{"id":"A","from":"player","content":[{"text":"A"}],"set":{"scene.location":"","scene.players":[],"scene.present":[]}}`,
		`{"id":"m","parent":"A","from":"model","content":[{"text":"M"}],"entries":[{"id":"note","text":"x","chance":50,"knownBy":"everyone"}]}`,
		`{"id":"C","parent":"m","from":"player","content":[{"text":"C"}]}`)
	second, _ := readPlay(t, story)
	first.Revision = func(id, ref string) uint64 {
		if id == "A" {
			return 1
		}
		return 0
	}
	second.Revision = first.Revision
	before := first.Initial()
	for i := range s.Messages[:2] {
		before = first.Apply(before, &s.Messages[i])
	}
	data, err := before.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	restored, err := second.UnmarshalState(data)
	if err != nil {
		t.Fatal(err)
	}
	evaluate := func(pl *troupe.Play, p *troupe.Point, seed troupe.Seed, reverse bool) map[string]string {
		active := p.Active(nil, seed)
		if reverse {
			slices.Reverse(active)
		}
		out := map[string]string{}
		for _, a := range active {
			if a.Entry.ID == "private" {
				continue
			}
			out[a.Ref()] = pl.Render(a.Entry.Text, troupe.RenderContext{Owner: a.Owner, EntryID: a.Entry.ID, State: p.State()}, seed)
		}
		return out
	}
	full := first.PointAt(first.Initial(), s.Messages, "")
	resumed := second.PointAt(restored, s.Messages[2:], "kai")
	want := evaluate(first, full, troupe.Seed{1}, false)
	if got := evaluate(second, resumed, troupe.Seed{1}, true); !maps.Equal(got, want) {
		t.Fatalf("restored draws %v, want %v", got, want)
	}
	if other := evaluate(second, resumed, troupe.Seed{2}, true); maps.Equal(other, want) {
		t.Error("changing the seed left every draw unchanged")
	}
}
