package troupe_test

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"slices"
	"strings"

	"github.com/TroupesAI/troupe-go"
)

// Reading a story reports a cast member naming no character.
func ExampleReadStory() {
	_, diags, err := troupe.ReadStory(strings.NewReader(`{"troupe": "0.16", "kind": "story",
		"characters": [{"id": "kai", "name": "Kai", "description": "A thief."}],
		"scenarios": [{"id": "heist", "cast": [{"seat":"you"}, {"character": "kai"}, {"character": "ghost"}]}]}`))
	if err != nil {
		log.Fatal(err)
	}
	for _, d := range diags {
		fmt.Println(d.Code, d.Location())
	}
	// Output:
	// UNKNOWN_REFERENCE /scenarios/0/cast/2/character
}

// A play gives the state at each message from its parent's, and evaluates
// conditions where the next message is being written.
func ExamplePlay() {
	st, _, err := troupe.ReadStory(strings.NewReader(`{"troupe": "0.16", "kind": "story",
		"characters": [{"id": "kai", "name": "Kai", "description": "A thief."}],
		"scenarios": [{"id": "heist", "cast": [{"seat":"you"}, {"character": "kai"}],
			"variables": [{"id": "bell", "type": "int", "by": ["player"], "description": "The last bell rung."}]}]}`))
	if err != nil {
		log.Fatal(err)
	}
	s, _, err := troupe.ReadSession(strings.NewReader(
		`{"troupe": "0.16", "kind": "session", "id": "play", "scenario": "heist", "characters": [{"id": "mara", "name": "Mara", "description": "A smuggler."}]}
{"id": "1", "from": "player", "char":"mara","content": [{"speaker": "mara", "text": "We wait for the bell."}], "set": {"scene.location":"","scene.players":["mara"],"scene.present":["kai","mara"],"state.bell": 7}}`))
	if err != nil {
		log.Fatal(err)
	}
	play, err := troupe.NewPlay(st, s)
	if err != nil {
		log.Fatal(err)
	}

	// A caller that keeps each message's state applies only the next one.
	state := play.Initial()
	for i := range s.Messages {
		state = play.Apply(state, &s.Messages[i])
	}
	bell, _ := state.Get("state.bell")
	fmt.Println("bell:", bell)

	// The message being written is for Kai, after message 1.
	point := play.PointAt(play.Initial(), s.Messages, "kai")
	ok, err := point.Eval("state.bell >= 7 && hit('bell')", "scenarios/heist")
	fmt.Println(ok, err)
	// Output:
	// bell: 7
	// true <nil>
}

// An opening makes a literal root. The next reply can draw on its text.
func ExamplePoint_Active() {
	st, ds, err := troupe.ReadStory(strings.NewReader(`{"troupe":"0.16","kind":"story",
 "characters":[{"id":"kai","name":"Kai","description":"A thief.",
 "entries":[{"id":"fear","text":"Kai fears heights.","keywords":["roof*"]}]}],
 "scenarios":[{"id":"heist","openings":[{"id":"rooftop","content":[{"text":"Rain on the {{random::roof::slates}}."}]}]}]}`))
	if err != nil || len(ds) != 0 {
		log.Fatal(err, ds)
	}
	s := &troupe.Session{Header: troupe.SessionHeader{
		ID: "chat", Scenario: "heist", Characters: []troupe.Character{{ID: "you", Name: "Mara", Description: troupe.Escape("A smuggler {{who never pays}}.")}},
	}}
	pl, err := troupe.NewPlay(st, s)
	if err != nil {
		log.Fatal(err)
	}
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // A repeatable example.
	root, err := pl.Root("rooftop", []string{"you"}, nil, nil, r.IntN)
	if err != nil {
		log.Fatal(err)
	}
	root.ID = "1"
	fmt.Println(root.Content[0].Text)
	point := pl.PointAt(pl.Initial(), []troupe.Message{root}, "kai")
	for _, entry := range point.Active(nil, nil) {
		fmt.Println(entry.Ref())
	}
	// Output:
	// Rain on the roof.
	// characters/kai/fear
}

// Write a session from the typed model, including a branch and its selected head.
func ExampleWriteSession() {
	s := troupe.Session{
		Header: troupe.SessionHeader{ID: "chat", Scenario: "trip", Head: "a"},
		Messages: []troupe.Message{
			{ID: "start", From: "system", Set: map[string]jsontext.Value{
				"scene.location": jsontext.Value(`""`), "scene.present": jsontext.Value(`[]`), "scene.players": jsontext.Value(`[]`),
			}},
			{ID: "a", Parent: "start", From: "model", Content: []troupe.Part{{Text: "Rain."}}},
			{ID: "b", Parent: "start", From: "model", Content: []troupe.Part{{Text: "Sun."}}},
		},
	}
	var out bytes.Buffer
	if err := troupe.WriteSession(&out, &s, nil); err != nil {
		log.Fatal(err)
	}
	saved, ds, err := troupe.ReadSession(&out)
	if err != nil || len(ds) > 0 {
		log.Fatal(err, ds)
	}
	fmt.Println(saved.Head(), len(saved.Messages))
	// Output:
	// a 3
}

// On import, a file a story holds as a data: URI can be stored apart, and
// its field set to the file's path, with every other byte kept as written.
func ExampleReplaceFileFields() {
	doc := []byte(`{"troupe": "0.16", "kind": "story", "cover": "data:image/png;base64,iVBORw0KGgo=", "ext": {"x.y": [1, 2.0]}}`)
	st, _, err := troupe.ReadStory(bytes.NewReader(doc))
	if err != nil {
		log.Fatal(err)
	}
	paths := map[string]string{}
	for f := range st.FileFields() {
		if f.MediaType != "" {
			fmt.Println(f.Pointer, f.MediaType, len(f.Data), "bytes")
			paths[f.Pointer] = "images/cover.png"
		}
	}
	doc, err = troupe.ReplaceFileFields(doc, paths)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(string(doc))
	// Output:
	// /cover image/png 8 bytes
	// {"troupe": "0.16", "kind": "story", "cover": "images/cover.png", "ext": {"x.y": [1, 2.0]}}
}

// A package's story.json, stored apart from its ZIP, reads back given the
// paths of the package's files, such as Package.Files.
func ExampleReadPackageStory() {
	doc := `{"troupe": "0.16", "kind": "story", "cover": "images/cover.png"}`
	st, diags, err := troupe.ReadPackageStory(strings.NewReader(doc), []string{"images/cover.png"})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(st.Cover, len(diags))

	// Without that file, the path names nothing.
	_, diags, err = troupe.ReadPackageStory(strings.NewReader(doc), nil)
	if err != nil {
		log.Fatal(err)
	}
	for _, d := range diags {
		fmt.Println(d.Code, d.File, d.Location())
	}
	// Output:
	// images/cover.png 0
	// UNREADABLE story.json /cover
}

// An editor renames a character, and every reference to it, with a JSON
// Patch, which a patch library applies to the stored story.json.
func ExampleStory_RenameID() {
	st, _, err := troupe.ReadStory(strings.NewReader(`{"troupe": "0.16", "kind": "story",
		"characters": [{"id": "kai_moreau", "name": "Kai Moreau", "description": "A thief."}],
		"scenarios": [{"id": "heist", "cast": [{"seat":"you"}, {"character": "kai_moreau"}],
			"entries": [{"id": "watch", "text": "The guard is near.", "when": "'kai_moreau' in scene.present"}]}]}`))
	if err != nil {
		log.Fatal(err)
	}
	if err := st.CheckID("/characters", "kai_moreau"); errors.Is(err, troupe.ErrIDTaken) {
		fmt.Println("taken")
	}
	patch, left, err := st.RenameID("/characters/0", "kai")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(string(patch), left)
	// Output:
	// taken
	// [{"op":"add","path":"/characters/0/id","value":"kai"},{"op":"replace","path":"/scenarios/0/cast/1/character","value":"kai"},{"op":"replace","path":"/scenarios/0/entries/0/when","value":"'kai' in scene.present"}] []
}

// An editor offers the state keys an opening's set can write, each with the
// variable that says how to enter its value.
func ExamplePlay_StateKeys() {
	st, _, err := troupe.ReadStory(strings.NewReader(`{"troupe": "0.16", "kind": "story",
		"characters": [{"id": "kai", "name": "Kai", "description": "A thief.",
			"variables": [{"id": "nerve", "type": "int", "min": 0, "max": 5, "description": "How steady Kai is."}]}],
		"scenarios": [{"id": "heist", "cast": [{"seat":"you"}, {"character": "kai"}],
			"variables": [
				{"id": "bell", "type": "int", "description": "The last bell rung."},
				{"id": "trust", "type": "int", "per": "cast", "description": "Trust in the player."},
				{"id": "loot", "type": "int", "per": "*", "description": "What the crew carries."}]}]}`))
	if err != nil {
		log.Fatal(err)
	}
	play, err := troupe.NewScenarioPlay(st, "heist")
	if err != nil {
		log.Fatal(err)
	}
	for k := range play.StateKeys() {
		if k.Variable == nil {
			fmt.Println(k.Name)
		} else {
			fmt.Println(k.Name, k.Variable.Type, k.Owner)
		}
	}
	// Output:
	// scene.location
	// scene.present
	// state.bell int heist
	// state.trust.you int heist
	// state.trust.kai int heist
	// state.loot int heist
	// characters.kai.nerve int kai
}

// A state panel can omit cast keys for unrevealed characters.
func ExampleState_RenderKey() {
	st, ds, err := troupe.ReadStory(strings.NewReader(`{"troupe":"0.16","kind":"story",
 "characters":[{"id":"kai","name":"Kai","description":"A thief."},{"id":"ghost","name":"The Ghost","description":"A rival."}],
 "scenarios":[{"id":"heist","cast":[{"character":"kai"},{"character":"ghost","spoiler":true}],
 "variables":[{"id":"trust","type":"int","per":"cast","description":"Trust in the player."}]}]}`))
	if err != nil || len(ds) > 0 {
		log.Fatal(err, ds)
	}
	play, err := troupe.NewPlay(st, nil)
	if err != nil {
		log.Fatal(err)
	}
	state := play.Initial()
	hidden := state.Spoilers()
	for k, x := range state.All() {
		if k.Key != "" && !slices.Contains(hidden, k.Key) {
			fmt.Println(state.RenderKey(k.Variable, k.Key), k.Variable.ID, state.RenderValue(k.Variable, x))
		}
	}
	// Output:
	// Kai trust 0
}

// A package's session, stored apart from its ZIP, reads back given the paths
// of the package's files.
func ExampleReadPackageSession() {
	session := `{"troupe": "0.16", "kind": "session", "id": "play", "scenario": "s", "characters": [{"id": "mara", "name": "Mara", "description": "A smuggler.", "avatar": "images/mara.webp"}]}`
	_, diags, err := troupe.ReadPackageSession(strings.NewReader(session), []string{"images/mara.webp"})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(len(diags))

	// Without that file, the path names nothing.
	_, diags, err = troupe.ReadPackageSession(strings.NewReader(session), nil)
	if err != nil {
		log.Fatal(err)
	}
	for _, d := range diags {
		fmt.Println(d.Code, d.File, d.Location())
	}
	// Output:
	// 0
	// UNREADABLE session.jsonl header/characters/0/avatar
}
