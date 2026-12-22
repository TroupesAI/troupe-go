package troupe_test

import (
	"encoding/json/v2"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/TroupesAI/troupe-go"
)

// own means the variables of the object a text or condition belongs to
// (Format 8.2), even when another owner shares its ID, so Check reports only
// the DUPLICATE_ID.
func TestCheckOwnSharedID(t *testing.T) {
	for _, c := range []struct{ name, story, at string }{
		{"scenario", `"characters":[{"id":"kai","name":"Kai","description":"{{own.nerve}}",
			"variables":[{"id":"nerve","type":"int","description":"n"}],
			"entries":[{"id":"e","when":"own.nerve >= 2","text":"t"}]}],
			"scenarios":[{"id":"kai","variables":[{"id":"bell","type":"int","description":"b"}],
			"entries":[{"id":"p","when":"own.bell > 0","text":"t"}]}]`, "/scenarios/0/id"},
		{"character", `"characters":[{"id":"kai","name":"Kai","description":"d"},
			{"id":"kai","name":"Kai","description":"{{own.nerve}}",
			"variables":[{"id":"nerve","type":"int","description":"n"}],
			"entries":[{"id":"e","when":"own.nerve >= 2","text":"t"}]}],
			"scenarios":[{"id":"s"}]`, "/characters/1/id"},
	} {
		t.Run(c.name, func(t *testing.T) {
			st, diags, err := troupe.ReadStory(strings.NewReader(`{"troupe":"0.15","kind":"story",` + c.story + `}`))
			if err != nil || diags != nil {
				t.Fatal(err, diags)
			}
			want := []troupe.Diagnostic{{Code: troupe.CodeDuplicateID, Pointer: c.at}}
			if got := troupe.Check(st, nil); !slices.Equal(got, want) {
				t.Errorf("Check = %v, want %v", got, want)
			}
		})
	}
}

// CheckChanges judges each state key of a message's changes, in order, from the
// state before the message, and its diagnostics with the spec's codes are
// those Check gives the message once it is recorded.
func TestCheckChanges(t *testing.T) {
	st, diags, err := troupe.ReadStory(strings.NewReader(`{"troupe":"0.15","kind":"story",
		"characters":[{"id":"a","name":"Ann","description":"d"}],
		"worlds":[{"id":"w","name":"W","description":"d","locations":[{"id":"dock","name":"Dock","description":"d"}]}],
		"scenarios":[{"id":"s","cast":[{},{"character":"a"}],"worlds":["w"],"variables":[
			{"id":"bell","type":"int","max":20,"by":["model"],"maxStep":2,"oneWay":true,"description":"d"},
			{"id":"trust","type":"int","per":"cast","max":100,"by":["model","player"],"maxStep":5,"description":"d"},
			{"id":"inv","type":"int","per":"*","by":["model"],"oneWay":true,"description":"d"},
			{"id":"phase","type":"enum","values":["calm","tense","open"],"by":["model"],"oneWay":true,"description":"d"},
			{"id":"tags","type":"set","by":["model"],"oneWay":true,"description":"d"},
			{"id":"lit","type":"bool","by":["model"],"oneWay":true,"description":"d"},
			{"id":"note","type":"string","description":"d"}]}]}`))
	if err != nil || diags != nil {
		t.Fatal(err, diags)
	}
	// The "*" map is left one key short of the limit.
	inv := make([]string, 254)
	for i := range inv {
		inv[i] = fmt.Sprintf(`"state.inv.k%d":1`, i)
	}
	s, diags, err := troupe.ReadSession(strings.NewReader(`{"troupe":"0.15","kind":"session","scenario":"s","characters":[{"id":"p","name":"Pat","description":"d"}],"players":["p"]}
{"id":"1","from":"player","content":[{"text":"x"}],"changes":[{"by":"player","set":{"state.bell":11,"state.trust.a":98,"state.inv.torch":2,"state.phase":"tense","state.tags":["x"],"state.lit":true,` + strings.Join(inv, ",") + `}}]}`))
	if err != nil || diags != nil {
		t.Fatal(err, diags)
	}
	play, err := troupe.NewPlay(st, s)
	if err != nil {
		t.Fatal(err)
	}
	before := play.Apply(play.Initial(), &s.Messages[0])

	at := func(code troupe.Code, pointer string) troupe.Diagnostic {
		return troupe.Diagnostic{Code: code, Pointer: pointer}
	}
	for _, c := range []struct {
		name, changes string
		want          []troupe.Diagnostic
	}{
		{"valid", `[{"by":"model","set":{"state.bell":13,"state.trust.a":93,"state.inv.torch":3,"state.inv.rope":0,"state.phase":"open",
			"state.tags":["y","x"],"state.lit":true,"scene.location":"dock","scene.present":["a","p"]}}]`, nil},
		{"spec", `[{"by":"model","set":{"state.nope":1,"state.trust.zed":1,"state.bell":"x","scene.location":"nowhere","scene.present":["zed"]}}]`, []troupe.Diagnostic{
			at(troupe.CodeUnknownLocation, "/changes/0/set/scene.location"),
			at(troupe.CodeUnknownCharacter, "/changes/0/set/scene.present/0"),
			at(troupe.CodeInvalidValue, "/changes/0/set/state.bell"),
			at(troupe.CodeUnknownStateKey, "/changes/0/set/state.nope"),
			at(troupe.CodeUnknownStateKey, "/changes/0/set/state.trust.zed"),
		}},
		{"map limit", `[{"by":"model","set":{"state.inv.k255":1}},{"by":"model","set":{"state.inv.k256":1}}]`, []troupe.Diagnostic{
			at(troupe.CodeInvalidValue, "/changes/1/set/state.inv.k256"),
		}},
		// A player's change may set the variables with player in by, and an
		// opening's is held to no rule.
		{"by", `[{"by":"player","set":{"state.bell":12,"state.trust.a":50,"state.note":"x"}},{"by":"model","set":{"state.note":"y"}},{"by":"opening","set":{"state.note":"z","state.bell":5}}]`, []troupe.Diagnostic{
			at(troupe.CodeBy, "/changes/0/set/state.bell"),
			at(troupe.CodeBy, "/changes/0/set/state.note"),
			at(troupe.CodeBy, "/changes/1/set/state.note"),
		}},
		// maxStep bounds the sum of a message's changes by "model", each
		// moving from the value before it, by the normalized value: trust.a
		// falls 8 and rises 10, since 104 is 100. It is reported at the last
		// that sets the state key, and a player's changes aren't bounded.
		{"maxStep", `[{"by":"model","set":{"state.bell":12,"state.trust.a":90}},{"by":"player","set":{"state.trust.p":50}},{"by":"model","set":{"state.bell":14,"state.trust.a":104}},
			{"by":"model","set":{"state.lit":true}}]`, []troupe.Diagnostic{
			at(troupe.CodeMaxStep, "/changes/2/set/state.bell"),
		}},
		{"maxStep invalid", `[{"by":"model","set":{"state.bell":20}},{"by":"model","set":{"state.bell":"x"}}]`, []troupe.Diagnostic{
			at(troupe.CodeMaxStep, "/changes/0/set/state.bell"),
			at(troupe.CodeInvalidValue, "/changes/1/set/state.bell"),
		}},
		{"maxStep around a player", `[{"by":"model","set":{"state.trust.a":95}},{"by":"player","set":{"state.trust.a":98}},{"by":"model","set":{"state.trust.a":95}}]`, []troupe.Diagnostic{
			at(troupe.CodeMaxStep, "/changes/2/set/state.trust.a"),
		}},
		{"maxStep after a player", `[{"by":"player","set":{"state.trust.a":50,"state.trust.p":50}},{"by":"model","set":{"state.trust.a":54,"state.trust.p":60}}]`, []troupe.Diagnostic{
			at(troupe.CodeMaxStep, "/changes/1/set/state.trust.p"),
		}},
		// An absent key of a "*" map counts as the default, 0.
		{"oneWay", `[{"by":"model","set":{"state.bell":10,"state.inv.torch":0,"state.inv.rope":-1,"state.phase":"calm","state.tags":["y"],"state.lit":false}}]`, []troupe.Diagnostic{
			at(troupe.CodeOneWay, "/changes/0/set/state.bell"),
			at(troupe.CodeOneWay, "/changes/0/set/state.inv.rope"),
			at(troupe.CodeOneWay, "/changes/0/set/state.inv.torch"),
			at(troupe.CodeOneWay, "/changes/0/set/state.lit"),
			at(troupe.CodeOneWay, "/changes/0/set/state.phase"),
			at(troupe.CodeOneWay, "/changes/0/set/state.tags"),
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var changes []troupe.Change
			if err := json.Unmarshal([]byte(c.changes), &changes); err != nil {
				t.Fatal(err)
			}
			got := play.CheckChanges(before, changes)
			if !slices.Equal(got, c.want) {
				t.Errorf("CheckChanges = %v, want %v", got, c.want)
			}

			recorded := *s
			recorded.Messages = append(slices.Clip(s.Messages), troupe.Message{ID: "2", Parent: "1", From: "model", Content: []troupe.Part{{Text: "x"}}, Changes: changes})
			var want []troupe.Diagnostic
			for _, d := range got {
				if d.Code != troupe.CodeBy && d.Code != troupe.CodeMaxStep && d.Code != troupe.CodeOneWay {
					d.Line, d.Message = 3, "2"
					want = append(want, d)
				}
			}
			if got := troupe.Check(st, &recorded); !slices.Equal(got, want) {
				t.Errorf("Check = %v, want %v", got, want)
			}
		})
	}
}

// A state key that ends in a dot is unknown, even when its variable's list
// holds "", which only SCHEMA reports. Taken for the variable's own state key,
// its value would replace the variable's keys, and the next change to one
// would panic.
func TestCheckEmptyKey(t *testing.T) {
	st, _, err := troupe.ReadStory(strings.NewReader(`{"troupe":"0.15","kind":"story",
		"scenarios":[{"id":"s","variables":[{"id":"side","type":"bool","per":["watch",""],"description":"d"}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	s, _, err := troupe.ReadSession(strings.NewReader(`{"troupe":"0.15","kind":"session","scenario":"s"}
{"id":"1","from":"player","content":[{"text":"x"}],"changes":[{"by":"player","set":{"state.side.":true}},{"by":"player","set":{"state.side.watch":true}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	want := []troupe.Diagnostic{{Code: troupe.CodeUnknownStateKey, Line: 2, Message: "1", Pointer: "/changes/0/set/state.side."}}
	if got := troupe.Check(st, s); !slices.Equal(got, want) {
		t.Errorf("Check = %v, want %v", got, want)
	}
}

// Check undoes a message's changes latest first before judging its sibling,
// so a key the message removes and sets again is put back as it was.
func TestCheckUndoOrder(t *testing.T) {
	st, diags, err := troupe.ReadStory(strings.NewReader(`{"troupe":"0.15","kind":"story",
		"scenarios":[{"id":"s","variables":[{"id":"inv","type":"int","per":"*","description":"d"}]}]}`))
	if err != nil || diags != nil {
		t.Fatal(err, diags)
	}
	// The root fills the map to the limit. The siblings around y each remove
	// k0 and set it again, so whichever is judged before y, y takes the map
	// past the limit only if k0 is put back.
	keys := make([]string, 256)
	for i := range keys {
		keys[i] = fmt.Sprintf(`"state.inv.k%d":1`, i)
	}
	again := `"from":"player","content":[{"text":"x"}],"changes":[{"by":"player","set":{"state.inv.k0":0}},{"by":"player","set":{"state.inv.k0":1}}]}`
	s, diags, err := troupe.ReadSession(strings.NewReader(strings.Join([]string{
		`{"troupe":"0.15","kind":"session","scenario":"s"}`,
		`{"id":"r","from":"player","content":[{"text":"x"}],"changes":[{"by":"player","set":{` + strings.Join(keys, ",") + `}}]}`,
		`{"id":"x1","parent":"r",` + again,
		`{"id":"y","parent":"r","from":"player","content":[{"text":"x"}],"changes":[{"by":"player","set":{"state.inv.n":1}}]}`,
		`{"id":"x2","parent":"r",` + again,
	}, "\n")))
	if err != nil || diags != nil {
		t.Fatal(err, diags)
	}
	want := []troupe.Diagnostic{{Code: troupe.CodeInvalidValue, Line: 4, Message: "y", Pointer: "/changes/0/set/state.inv.n"}}
	if got := troupe.Check(st, s); !slices.Equal(got, want) {
		t.Errorf("Check = %v, want %v", got, want)
	}
}

// A character's or world's texts and conditions are checked against each
// scenario that uses it, or against none when no scenario does (Format 10.2).
// A character without an ID, and all but the first with an ID, are never in
// use.
func TestCheckScenarioUses(t *testing.T) {
	bell := `"variables":[{"id":"bell","type":"int","description":"b"}]`
	character := `"name":"Kai","description":"{{state.bell}}","entries":[{"id":"e","text":"t","when":"state.bell > 1"}]`
	world := `"name":"W","description":"{{state.bell}}","entries":[{"id":"e","text":"t","when":"state.bell > 1"}]`
	for _, c := range []struct {
		name, story string
		at          string // the object whose text and condition fail; "" for none
	}{
		{"every scenario declares it", `"characters":[{"id":"kai",` + character + `}],
			"scenarios":[{"id":"s",` + bell + `},{"id":"r",` + bell + `}]`, ""},
		{"a scenario with other variables", `"characters":[{"id":"kai",` + character + `}],
			"scenarios":[{"id":"s",` + bell + `},{"id":"r","variables":[{"id":"gong","type":"int","description":"g"}]}]`, "/characters/0"},
		{"a scenario without variables", `"characters":[{"id":"kai",` + character + `}],
			"scenarios":[{"id":"s",` + bell + `},{"id":"r"}]`, "/characters/0"},
		{"only a scenario that doesn't use it lacks it", `"characters":[{"id":"kai",` + character + `}],
			"scenarios":[{"id":"s","cast":[{},{"character":"kai"}],` + bell + `},{"id":"r","cast":[{}]}]`, ""},
		{"no scenario uses it", `"characters":[{"id":"kai",` + character + `}],
			"scenarios":[{"id":"s","cast":[{}],` + bell + `}]`, "/characters/0"},
		{"a character without an ID", `"characters":[{` + character + `}],
			"scenarios":[{"id":"s",` + bell + `}]`, "/characters/0"},
		{"a character with another's ID", `"characters":[{"id":"kai","name":"Kai","description":"d"},{"id":"kai",` + character + `}],
			"scenarios":[{"id":"s",` + bell + `}]`, "/characters/1"},
		{"a world", `"worlds":[{"id":"w",` + world + `}],
			"scenarios":[{"id":"s","worlds":["w"],` + bell + `},{"id":"r","worlds":[]}]`, ""},
		{"a world without an ID", `"worlds":[{"id":"",` + world + `}],
			"scenarios":[{"id":"s","worlds":[""],` + bell + `}]`, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			st, _, err := troupe.ReadStory(strings.NewReader(`{"troupe":"0.15","kind":"story",` + c.story + `}`))
			if err != nil {
				t.Fatal(err)
			}
			var want []troupe.Diagnostic
			if c.at != "" {
				want = []troupe.Diagnostic{
					{Code: troupe.CodeUnknownMacro, Pointer: c.at + "/description"},
					{Code: troupe.CodeCELError, Pointer: c.at + "/entries/0/when"},
				}
			}
			got := slices.DeleteFunc(troupe.Check(st, nil), func(d troupe.Diagnostic) bool { return d.Code == troupe.CodeDuplicateID })
			if !slices.Equal(got, want) {
				t.Errorf("Check = %v, want %v", got, want)
			}
		})
	}
}
