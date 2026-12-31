package troupe_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/TroupesAI/troupe-go"
)

// Applicable includes disabled and private lore. Only the entries
// retrieval could newly activate should reach a retrieval query.
func TestActiveRetrieved(t *testing.T) {
	play, s := readPlay(t, `{"troupe":"0.16","kind":"story",
		"characters":[{"id":"a","name":"Ann","description":"d"}],
		"worlds":[{"id":"w","name":"W","entries":[
			{"id":"later","text":"t","retrievable":true,"when":"false"},
			{"id":"off","text":"t","retrievable":true,"disabled":true},
			{"id":"secret","text":"t","retrievable":true,"knownBy":["narrator"]},
			{"id":"both","text":"t","retrievable":true,"keywords":["rope"]},
			{"id":"search","text":"t","retrievable":true,"keywords":["lantern"]}]}],
		"scenarios":[{"id":"s"}]}`,
		`{"troupe":"0.16","kind":"session","id":"x","scenario":"s"}`,
		`{"id":"1","from":"model","char":"a","content":[{"text":"Rope!"}],"set":{"scene.present":["a"],"scene.players":[],"scene.location":""}}`)
	p := play.PointAt(play.Initial(), s.Messages, "a")
	var applicable, known []string
	for owner, e := range p.Applicable() {
		applicable = append(applicable, e.ID)
		if p.State().KnowsEntry("a", owner, &e) {
			known = append(known, e.ID)
		}
	}
	if !slices.Equal(applicable, []string{"later", "off", "secret", "both", "search"}) || !slices.Equal(known, []string{"later", "off", "both", "search"}) {
		t.Errorf("applicable %v, known %v", applicable, known)
	}
	got := refs(p.Retrievable())
	if !slices.Equal(got, []string{"worlds/w/search"}) {
		t.Errorf("retrievable %v", got)
	}
	if active := refs(p.Active(got, nil)); !slices.Equal(active, []string{"worlds/w/both", "worlds/w/search"}) {
		t.Errorf("active %v", active)
	}
}

func TestActivePlacement(t *testing.T) {
	play, _ := readPlay(t, `{"troupe":"0.16","kind":"story","scenarios":[{"id":"s","entries":[
		{"id":"plain","text":"t"},
		{"id":"rule","text":"t","priority":40,"position":"system"},
		{"id":"deep","text":"t","depth":0}]}]}`)
	var got []string
	for _, a := range play.PointAt(play.Initial(), nil, "").Active(nil, nil) {
		got = append(got, fmt.Sprintf("%s %d %q", a.Ref(), a.Priority(), a.Position()))
	}
	if want := []string{`scenarios/s/plain 50 "context"`, `scenarios/s/rule 40 "system"`, `scenarios/s/deep 50 ""`}; !slices.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
}

// A long scan must still check the ends of a candidate and keep parts
// separate, even when every three-byte span occurs (Format 7.2).
func TestActiveLongScan(t *testing.T) {
	var misses []string
	for i := range 100 {
		misses = append(misses, fmt.Sprintf("term%d", i))
	}
	entries := []troupe.Entry{
		{ID: "absent", Keywords: misses},
		{ID: "split", Keywords: []string{"stormlamp*"}},
		{ID: "inside", When: "hit('lamp')"},
		{ID: "folded", Keywords: []string{"café"}, When: "hit('lamp*') && hit('go')"},
		{ID: "end", When: "hit('最後') && !hit('**')"},
	}
	play, err := troupe.NewPlay(&troupe.Story{Scenarios: []troupe.Scenario{{ID: "s", Entries: entries}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	parts := make([]troupe.Part, 100)
	for i := range parts {
		parts[i].Text = strings.Repeat("The traveler looked out. ", 100)
	}
	parts[len(parts)-2].Text += "stormla mlamp storm"
	parts[len(parts)-1].Text = "lamps " + parts[len(parts)-1].Text + "GO CAFE\u0301 最後"
	p := play.PointAt(play.Initial(), []troupe.Message{{ID: "1", From: "player", Content: parts}}, "narrator")
	if got := refs(p.Active(nil, nil)); !slices.Equal(got, []string{"scenarios/s/folded", "scenarios/s/end"}) {
		t.Errorf("active %v", got)
	}
}

func readPlay(t *testing.T, story string, session ...string) (*troupe.Play, *troupe.Session) {
	t.Helper()
	st, diags, err := troupe.ReadStory(strings.NewReader(story))
	if err != nil || diags != nil {
		t.Fatal(err, diags)
	}
	var s *troupe.Session
	if session != nil {
		s, diags, err = troupe.ReadSession(strings.NewReader(strings.Join(session, "\n")))
		if err != nil || diags != nil {
			t.Fatal(err, diags)
		}
	}
	play, err := troupe.NewPlay(st, s)
	if err != nil {
		t.Fatal(err)
	}
	return play, s
}

func refs(active []troupe.ActiveEntry) []string {
	var out []string
	for _, a := range active {
		out = append(out, a.Ref())
	}
	return out
}
