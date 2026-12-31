package troupe_test

import (
	"slices"
	"testing"
)

func TestCast(t *testing.T) {
	play, s := readPlay(t, `{"troupe":"0.16","kind":"story",
		"characters":[{"id":"a","name":"Ann","description":"Ann."},{"id":"g","name":"Ghost","description":"A ghost."}],
		"scenarios":[{"id":"s","mode":"narrator","narratorName":"the Chorus","cast":[
			{"seat":"you","notes":"Guide."},{"character":"a"},{"character":"g","player":true,"spoiler":true}]}]}`,
		`{"troupe":"0.16","kind":"session","id":"x","scenario":"s","characters":[{"id":"you","name":"Pat","description":"Pat."}]}`,
		`{"id":"1","from":"system","set":{"scene.location":"","scene.present":["a","you"],"scene.players":["g"]}}`,
		`{"id":"2","parent":"1","from":"system","set":{"scene.present":["g"],"scene.players":[]}}`)
	if play.Mode() != "narrator" || play.NarratorName() != "the Chorus" {
		t.Errorf("got %s, %s", play.Mode(), play.NarratorName())
	}
	if roles := play.Cast(); len(roles) != 3 || roles[0].Seat != "you" || roles[2].Player == nil || !*roles[2].Player || len(play.Initial().Cast()) != 1 {
		t.Fatalf("available roles: %+v, initial cast: %+v", roles, play.Initial().Cast())
	}
	root := play.Apply(play.Initial(), &s.Messages[0])
	after := play.Apply(root, &s.Messages[1])
	cast := root.Cast()
	if len(cast) != 3 || cast[0].Character.ID != "you" || cast[0].Notes != "Guide." || !cast[0].Seat || cast[0].Player || !cast[2].Player || !cast[2].Spoiler {
		t.Fatalf("cast at root: %+v", cast)
	}
	if !slices.Equal(root.Spoilers(), []string{"g"}) || len(after.Spoilers()) != 0 || after.Cast()[2].Player {
		t.Errorf("after reveal: %+v, spoilers %v -> %v", after.Cast(), root.Spoilers(), after.Spoilers())
	}

	alone, _ := readPlay(t, `{"troupe":"0.16","kind":"story","characters":[{"id":"a","name":"Ann","description":"Ann."}],"scenarios":[{"id":"s"}]}`)
	if roles := alone.Cast(); len(roles) != 2 || roles[0].Seat != "you" || roles[1].Character != "a" {
		t.Errorf("default cast: %+v", roles)
	}
}

func TestMessageSpeaker(t *testing.T) {
	play, s := readPlay(t, `{"troupe":"0.16","kind":"story",
		"characters":[{"id":"guide","name":"Ann","description":"x"}],
		"scenarios":[{"id":"s","cast":[{"seat":"you"},{"character":"guide","player":true}]}]}`,
		`{"troupe":"0.16","kind":"session","id":"x","scenario":"s","characters":[{"id":"you","name":"Pat","description":"x"}]}`,
		`{"id":"r","from":"model","char":"guide","set":{"scene.present":["guide"],"scene.players":[],"scene.location":""},"content":[{"text":"Hi"},{"speaker":"you","text":"Hey"},{"speaker":"narrator","text":"Rain"}]}`,
		`{"id":"join","parent":"r","from":"system","set":{"scene.players":["guide"],"scene.present":["you"]}}`,
		`{"id":"other","parent":"r","from":"model","content":[{"text":"Wind"}]}`)
	root := &s.Messages[0]
	for i, want := range []string{"guide", "you", ""} {
		if got := root.Speaker(&root.Content[i]); got != want {
			t.Errorf("part %d: speaker %q, want %q", i, got, want)
		}
	}
	if other := &s.Messages[2]; other.Speaker(&other.Content[0]) != "" {
		t.Error("part without speaker or message char was not narration")
	}
	for _, tc := range []struct{ at, guide, seat string }{
		{"join", "Ann", "Pat"}, {"r", "guide", "you"}, {"other", "guide", "you"},
	} {
		state, err := play.StateAt(tc.at)
		if err != nil {
			t.Fatal(err)
		}
		if guide, seat := state.CharacterName("guide"), state.CharacterName("you"); guide != tc.guide || seat != tc.seat {
			t.Errorf("at %s: names %q, %q, want %q, %q", tc.at, guide, seat, tc.guide, tc.seat)
		}
	}
}
