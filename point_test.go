package troupe_test

import (
	"strings"
	"testing"

	"github.com/TroupesAI/troupe-go"
)

// A saved state and a suffix covering the scan must give the same point
// as replaying the entire path.
func TestPointAtRecent(t *testing.T) {
	play, s := readPlay(t, `{"troupe":"0.16","kind":"story","scenarios":[{"id":"s","variables":[{"id":"n","type":"int","description":"d"}]}]}`,
		`{"troupe":"0.16","kind":"session","id":"x","scenario":"s"}`,
		`{"id":"1","from":"system","content":[{"text":"The lamp is lit."}],"set":{"scene.present":[],"scene.players":[],"scene.location":"","state.n":1}}`,
		`{"id":"2","parent":"1","from":"player","content":[{"text":"A rope."}]}`,
		`{"id":"3","parent":"2","from":"model","at":"2026-10-17T10:01:00Z","content":[{"text":"A key."}]}`,
		`{"id":"4","parent":"3","from":"player","hidden":true,"at":"2026-10-17T10:02:00Z","content":[{"text":"A secret."}]}`,
		`{"id":"5","parent":"4","from":"model","content":[{"text":"Morning."}]}`,
		`{"id":"6","parent":"5","from":"player","content":[{"text":"A bell."}]}`)
	before := play.Initial()
	for i, m := range s.Messages[:4] {
		p := play.PointAt(before, s.Messages[i:], "")
		got, err := p.Eval("round == 3 && state.n == 1 && !hit('key') && hit('morning') && hit('bell')", "scenarios/s")
		if err != nil || !got {
			t.Errorf("from message %s: %v, %v", m.ID, got, err)
		}
		before = play.Apply(before, &m)
	}
}

// A stream-safe normalizer can insert a joiner before the cedilla,
// preventing its reordering and composition with the initial c.
// A joiner written by the author must survive.
func TestKeywordLongRun(t *testing.T) {
	play, _ := readPlay(t, `{"troupe":"0.16","kind":"story","scenarios":[{"id":"s"}]}`)
	marks := strings.Repeat("\u0301", 31)
	path := []troupe.Message{{ID: "1", From: "system", Content: []troupe.Part{{Text: "c" + marks + "\u0327 a\u034fb"}}}}
	p := play.PointAt(play.Initial(), path, "")
	got, err := p.Eval("hit('ç"+marks+"') && !hit('ab')", "scenarios/s")
	if err != nil || !got {
		t.Errorf("long run: %v, %v", got, err)
	}
}

func TestConditionError(t *testing.T) {
	play, _ := readPlay(t, `{"troupe":"0.16","kind":"story","scenarios":[{"id":"s"}]}`)
	p := play.PointAt(play.Initial(), nil, "")
	_, err := p.Eval("round == 'private'", "scenarios/s")
	if err == nil || strings.Contains(err.Error(), "private") {
		t.Errorf("condition error %v", err)
	}
}
