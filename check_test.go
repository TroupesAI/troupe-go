package troupe_test

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"slices"
	"strings"
	"testing"

	"github.com/TroupesAI/troupe-go"
)

// A duplicate owner still reads its own declarations (Format 8.2).
func TestCheckOwnSharedID(t *testing.T) {
	_, ds, err := troupe.ReadStory(strings.NewReader(`{"troupe":"0.16","kind":"story","characters":[
		{"id":"kai","name":"Kai","description":"d"},
		{"id":"kai","name":"Kai","description":"{{own.nerve}}","variables":[{"id":"nerve","type":"int","description":"n"}],
		"entries":[{"id":"e","when":"own.nerve >= 2","text":"t"}]}]}`))
	if err != nil || !slices.Equal(ds, []troupe.Diagnostic{{Code: troupe.CodeDuplicateID, Pointer: "/characters/1/id"}}) {
		t.Fatal(err, ds)
	}
}

// A session may refer to an absent character, but an authored initial
// value still has to be a character ID (Format 8.5, 11.6).
func TestHeaderCharacterValue(t *testing.T) {
	_, ds, err := troupe.ReadSession(strings.NewReader(`{"troupe":"0.16","kind":"session","id":"s","scenario":"s","characters":[{"id":"a","name":"A","description":"","variables":[{"id":"v","description":"d","type":"character","initial":"not an ID"}]}]}`))
	want := []troupe.Diagnostic{{Code: troupe.CodeInvalidValue, Line: 1, Pointer: "/characters/0/variables/0/initial"}}
	if err != nil || !slices.Equal(ds, want) {
		t.Fatal(err, ds)
	}
}

func TestSessionConditionOwners(t *testing.T) {
	_, ds, err := troupe.ReadSession(strings.NewReader(`{"troupe":"0.16","kind":"session","id":"s","scenario":"s"}
{"id":"r","from":"system","set":{"scene.location":"","scene.present":[],"scene.players":[]},"entries":[` +
		`{"id":"a","text":"x","knownBy":"everyone","when":"worlds.you.tide > 0"},` +
		`{"id":"b","text":"x","knownBy":"everyone","when":"worlds.player.fog"},` +
		`{"id":"c","text":"x","knownBy":"everyone","when":"characters.everyone.likes"},` +
		`{"id":"d","text":"x","knownBy":"everyone","when":"characters.you.likes && characters.gone.mood == 'calm'"}]}`))
	if err != nil || !slices.Equal(locations(ds), []string{
		"CONDITION_ERROR message:r/entries/0/when",
		"CONDITION_ERROR message:r/entries/1/when",
		"CONDITION_ERROR message:r/entries/2/when",
	}) {
		t.Error(err, ds)
	}
}

func TestCheckChanges(t *testing.T) {
	st, ds, err := troupe.ReadStory(strings.NewReader(`{"troupe":"0.16","kind":"story",
		"characters":[{"id":"a","name":"Ann","description":"d"}],
		"scenarios":[{"id":"s","variables":[
		{"id":"bell","type":"int","max":20,"maxStep":2,"oneWay":true,"description":"d"},
		{"id":"trust","type":"int","per":"cast","max":100,"by":["model","player"],"maxStep":5,"description":"d"},
		{"id":"inv","type":"int","per":"*","description":"d"},
		{"id":"phase","type":"enum","values":["calm","tense","open"],"oneWay":true,"description":"d"},
		{"id":"tags","type":"set","oneWay":true,"description":"d"},
		{"id":"lit","type":"bool","oneWay":true,"description":"d"},
		{"id":"note","type":"string","by":[],"description":"d"}]}]}`))
	if err != nil || len(ds) > 0 {
		t.Fatal(err, ds)
	}
	play, err := troupe.NewPlay(st, nil)
	if err != nil {
		t.Fatal(err)
	}
	set := func(s string) map[string]jsontext.Value {
		t.Helper()
		var m map[string]jsontext.Value
		if err := json.Unmarshal([]byte(s), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	before := play.Apply(play.Initial(), &troupe.Message{Set: set(`{"state.bell":11,"state.trust.a":98,"state.phase":"tense","state.tags":["x"],"state.lit":true}`)})
	at := func(code troupe.Code, key string) troupe.Diagnostic {
		return troupe.Diagnostic{Code: code, Pointer: "/set/" + key}
	}
	for _, tc := range []struct {
		by, changes string
		want        []troupe.Diagnostic
	}{
		{"model", `{"state.bell":13,"state.trust.a":93,"state.inv":{"silver coin":0},"state.phase":"open","state.tags":["y","x"],"state.lit":true,"scene.present":["a"]}`, nil},
		{"model", `{"state.nope":1,"state.trust.zed":1,"state.bell":21,"scene.location":"nowhere","scene.present":["zed"]}`, []troupe.Diagnostic{
			at(troupe.CodeUnknownReference, "scene.location"),
			at(troupe.CodeUnknownReference, "scene.present/0"),
			at(troupe.CodeInvalidValue, "state.bell"),
			at(troupe.CodeUnknownReference, "state.nope"),
			at(troupe.CodeUnknownReference, "state.trust.zed"),
		}},
		{"player", `{"state.bell":12,"state.trust.a":50}`, []troupe.Diagnostic{
			at(troupe.CodeBy, "state.bell"),
		}},
		{"model", `{"state.note":"x","state.bell":14,"state.trust.a":92}`, []troupe.Diagnostic{
			at(troupe.CodeMaxStep, "state.bell"),
			at(troupe.CodeBy, "state.note"),
			at(troupe.CodeMaxStep, "state.trust.a"),
		}},
		{"model", `{"state.bell":10,"state.phase":"calm","state.tags":["y"],"state.lit":false}`, []troupe.Diagnostic{
			at(troupe.CodeOneWay, "state.bell"),
			at(troupe.CodeOneWay, "state.lit"),
			at(troupe.CodeOneWay, "state.phase"),
			at(troupe.CodeOneWay, "state.tags"),
		}},
	} {
		if got := play.CheckChanges(before, tc.by, set(tc.changes)); !slices.Equal(got, tc.want) {
			t.Errorf("%s %s: got %v, want %v", tc.by, tc.changes, got, tc.want)
		}
	}
}
