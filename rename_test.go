package troupe_test

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/TroupesAI/troupe-go"
)

// Every occurrence of each ID in references is a reference to it: in cast
// members, worlds, parents, knownBy, speakers, the state keys and scene
// values of sets, cast keys and character values, macros, and the names and
// literals of conditions.
const references = `{"troupe": "0.16", "kind": "story",
	"characters": [
		{"id": "kai", "name": "Kai", "description": "{{own.nerve}}.",
			"examples": [[{"speaker": "kai", "text": "Hi."}, {"speaker": "player", "text": "Hey."}]],
			"entries": [{"id": "fear", "text": "Heights.", "knownBy": ["kai", "narrator"],
				"when": "char == 'kai' && self == \"kai\" && 'kai' in scene.present && player != 'kai' && 'kai' in scene.players && char in ['kai', 'mara'] && own.nerve > 1"}],
			"variables": [{"id": "nerve", "type": "int", "description": "{{own.nerve}}"}]},
		{"id": "mara", "name": "Mara", "description": "Mara.",
			"entries": [{"id": "fear", "text": "Rats.", "when": "scene.location == 'vault' || 'vault' in scene.within"}]}],
	"worlds": [{"id": "harbor", "name": "Harbor",
		"locations": [{"id": "vault", "name": "The Vault"}, {"id": "cellar", "name": "Cellar", "parent": "vault"}],
		"entries": [{"id": "storm", "text": "Rain.", "when": "self == 'harbor' && own.tide > 0"}],
		"variables": [{"id": "tide", "type": "int", "description": "d"}]}],
	"scenarios": [{"id": "heist", "premise": "{{state.bell}}, {{characters.kai.nerve}}, {{state.trust.kai}}, {{worlds.harbor.tide}}.",
		"cast": [{"seat":"guest"}, {"character": "kai", "notes": "{{state.trust.kai}}"}, {"character": "mara"}],
		"worlds": ["harbor"],
		"variables": [
			{"id": "bell", "type": "int", "description": "d"},
			{"id": "trust", "type": "int", "per": "cast", "initial": 1, "initialFor":{"kai":5,"guest":1}, "description": "d"},
			{"id":"leader","type":"character","initial":"kai","labels":{"kai":"The thief"},"description":"d"},
			{"id": "inventory", "type": "int", "per": "*", "description": "d"}],
		"openings": [{"id": "dawn",
			"set": {"scene.location": "vault", "scene.present": ["kai"], "characters.kai.nerve": 2, "state.trust.kai": 3,
				"state.leader":"kai", "state.trust.guest":1, "state.inventory":{"rope":1}, "state.bell": 1, "worlds.harbor.tide": 2},
			"content": [{"speaker": "kai", "knownBy": ["kai"], "text": "{{state.bell}}"}]}],
		"entries": [{"id": "plan", "text": "{{random::Go {{state.trust['kai']}}::{{state.trust.guest}}}}", "when": "opening == 'dawn' && scenario == 'heist' && self == 'heist' && state.bell > 0 && state.trust['kai'] > 2 && 'kai' in state.trust && state.leader=='kai' && (hit('café') || char == 'guest' || characters . kai . nerve >= 0) && worlds.harbor.tide > 0"}]}]}`

// RenameID rewrites every reference to what it renames, for each kind of
// object, and leaves nothing.
func TestRenameID(t *testing.T) {
	st, diags, err := troupe.ReadStory(strings.NewReader(references))
	if err != nil || len(diags) > 0 {
		t.Fatal(err, diags)
	}
	for _, c := range []struct{ object, old, id string }{
		{"/characters/0", "kai", "kai_m"},
		{"/characters/0/variables/0", "nerve", "grit"},
		{"/worlds/0", "harbor", "port"},
		{"/worlds/0/locations/0", "vault", "safe"},
		{"/worlds/0/variables/0", "tide", "swell"},
		{"/worlds/0/entries/0", "storm", "gale"},
		{"/scenarios/0", "heist", "job"},
		{"/scenarios/0/openings/0", "dawn", "dusk"},
		{"/scenarios/0/variables/0", "bell", "chime"},
		{"/scenarios/0/variables/1", "trust", "faith"},
		{"/scenarios/0/cast/0", "guest", "visitor"},
	} {
		patch, left, err := st.RenameID(c.object, c.id)
		if err != nil || left != nil {
			t.Errorf("%s: %v, left %v", c.object, err, left)
			continue
		}
		got := apply(t, references, patch)
		var want any
		if err := json.Unmarshal([]byte(strings.ReplaceAll(references, c.old, c.id)), &want); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %s gives %v", c.object, patch, got)
		}
	}
}

// An inventory's keys and ordinary strings are literal, even when they
// coincide with IDs. A collision or broken expression needs author input.
func TestRenameIDLeaves(t *testing.T) {
	const doc = `{"troupe":"0.16","kind":"story",
 "characters":[{"id":"kai","name":"Kai","description":"d"}],
 "scenarios":[{"id":"s","variables":[
 {"id":"lead","type":"string","description":"d","initial":"kai"},
 {"id":"pair","type":"character","per":"cast","description":"d","initialFor":{"kai":"kai","new":"kai"}},
 {"id":"crew","type":"character","per":"*","initial":{"kai":"kai"},"description":"d"}],
 "premise":"{{state.crew.kai}}",
 "entries":[{"id":"e","text":"t","when":"state.lead == 'kai' && 'kai' in state.crew && hit('kai')"},
 {"id":"bad","text":"x","when":"characters.kai.nerve >"}]}]}`
	st, _, err := troupe.ReadStory(strings.NewReader(doc))
	if err != nil {
		t.Fatal(err)
	}
	patch, left, err := st.RenameID("/characters/0", "new")
	if err != nil || !slices.Equal(slices.Sorted(slices.Values(left)), []string{"/scenarios/0/entries/1/when", "/scenarios/0/variables/1/initialFor/kai"}) {
		t.Fatalf("%v, left %v", err, left)
	}
	want := strings.NewReplacer(`"id":"kai"`, `"id":"new"`, `"kai":"kai"`, `"kai":"new"`, `"new":"kai"`, `"new":"new"`).Replace(doc)
	var expected any
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Fatal(err)
	}
	if got := apply(t, doc, patch); !reflect.DeepEqual(got, expected) {
		t.Errorf("incorrect patch %s", patch)
	}
}

// RenameID refuses a pointer that names no object with an ID, and an ID the
// object can't take (Format 2.3), with an error that says which. Renaming to
// the same ID is an empty patch.
func TestRenameIDErrors(t *testing.T) {
	st, _, err := troupe.ReadStory(strings.NewReader(`{"troupe": "0.16", "kind": "story",
		"characters": [{"id": "kai", "name": "Kai", "description": "d"}, {"id": "mara", "name": "Mara", "description": "d"},
			{"id": "mara", "name": "Mara", "description": "d"}],
		"scenarios": [{"id": "heist", "variables": [{"id": "bell", "type": "int", "description": "d"}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		object, id string
		want       error
	}{
		{"/characters/0", "mara", troupe.ErrIDTaken},
		{"/characters/0", "heist", troupe.ErrIDTaken},
		{"/characters/1", "heist", troupe.ErrIDTaken},
		{"/characters/0", "session", troupe.ErrIDInvalid},
		{"/characters/0", "in", troupe.ErrIDInvalid},
		{"/characters/0", "Kai", troupe.ErrIDInvalid},
		{"/characters/1", "Mara", troupe.ErrIDInvalid},
		{"/characters/3", "elena", troupe.ErrBadPointer},
		{"/characters", "elena", troupe.ErrBadPointer},
		{"/characters/0/id", "elena", troupe.ErrBadPointer},
		{"/cast/0", "elena", troupe.ErrBadPointer},
	} {
		if patch, _, err := st.RenameID(c.object, c.id); !errors.Is(err, c.want) {
			t.Errorf("%s to %s: %v, and %s", c.object, c.id, err, patch)
		}
	}
	if patch, left, err := st.RenameID("/characters/0", "kai"); string(patch) != "[]" || left != nil || err != nil {
		t.Errorf("to its own ID: %s, %v, %v", patch, left, err)
	}
}

// RenameID gives an object whose ID another shares (DUPLICATE_ID) the new ID
// alone, leaves every reference that could refer to it, but not one only the
// other can mean, and doesn't change the story.
func TestRenameIDShared(t *testing.T) {
	st, _, err := troupe.ReadStory(strings.NewReader(`{"troupe": "0.16", "kind": "story",
		"characters": [
			{"id": "mara", "name": "Mara", "description":"{{own.calm}}", "variables": [{"id": "calm", "type": "int", "description": "d"}]},
			{"id": "mara", "name": "Mara", "description":"{{own.nerve}}", "variables": [{"id": "nerve", "type": "int", "description": "d"}]},
			{"id": "bell", "name": "Bell", "description":"d"}],
		"worlds": [{"id": "harbor", "name": "Harbor",
			"locations": [{"id": "vault", "name": "Vault"}, {"id": "vault", "name": "Vault"}, {"id": "cellar", "name": "Cellar", "parent": "vault"}]}],
		"scenarios": [{"id": "heist","premise":"{{characters.mara.nerve}}", "cast": [{"seat":"guest"}, {"character": "mara"}, {"character": "bell"}],
			"variables": [{"id": "bell", "type": "int", "description": "d"}],
			"openings": [{"id": "dawn"}, {"id": "dawn"}],
			"entries": [{"id": "e", "text": "t", "when": "'mara' in scene.present && opening == 'dawn'"}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	before, _ := json.Marshal(st)
	for _, c := range []struct {
		object, id string
		left       []string
	}{
		{"/characters/1", "mara_b", []string{"/scenarios/0/cast/1/character", "/scenarios/0/entries/0/when", "/scenarios/0/premise"}},
		{"/scenarios/0/openings/1", "dusk", []string{"/scenarios/0/entries/0/when"}},
		{"/worlds/0/locations/1", "safe", []string{"/worlds/0/locations/2/parent"}},
	} {
		patch, left, err := st.RenameID(c.object, c.id)
		want := `[{"op":"add","path":"` + c.object + `/id","value":"` + c.id + `"}]`
		if err != nil || string(patch) != want || !slices.Equal(slices.Sorted(slices.Values(left)), c.left) {
			t.Errorf("%s: %s, left %q, %v; want left %q", c.object, patch, left, err, c.left)
		}
	}
	if after, _ := json.Marshal(st); string(after) != string(before) {
		t.Errorf("the story is now %s", after)
	}
}

// operation is an operation of the JSON Patch RenameID returns.
type operation struct {
	Op    string `json:"op"`
	From  string `json:"from"`
	Path  string `json:"path"`
	Value any    `json:"value"`
}

// apply returns doc with patch applied, failing for an operation other than
// the add, replace and move RenameID writes, or one RFC 6902 can't apply.
func apply(t *testing.T, doc string, patch jsontext.Value) any {
	t.Helper()
	var v any
	var ops []operation
	if err := json.Unmarshal([]byte(doc), &v); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(patch, &ops); err != nil {
		t.Fatal(err)
	}
	// at returns the object or array holding the value at p, and its token.
	at := func(p string) (any, string) {
		tokens := slices.Collect(jsontext.Pointer(p).Tokens())
		parent := v
		for _, tok := range tokens[:len(tokens)-1] {
			switch c := parent.(type) {
			case map[string]any:
				parent = c[tok]
			case []any:
				i, _ := strconv.Atoi(tok)
				parent = c[i]
			}
		}
		return parent, tokens[len(tokens)-1]
	}
	for _, op := range ops {
		value := op.Value
		if op.Op == "move" {
			parent, tok := at(op.From)
			m, _ := parent.(map[string]any)
			var ok bool
			if value, ok = m[tok]; !ok {
				t.Fatalf("%s: from names no member", op.From)
			}
			delete(m, tok)
		}
		parent, tok := at(op.Path)
		switch c := parent.(type) {
		case map[string]any:
			if _, ok := c[tok]; !ok && op.Op == "replace" {
				t.Fatalf("%s: replaces no member", op.Path)
			}
			c[tok] = value
		case []any:
			i, err := strconv.Atoi(tok)
			if err != nil || i >= len(c) || op.Op != "replace" {
				t.Fatalf("%s %s: not a replace of an item", op.Op, op.Path)
			}
			c[i] = value
		default:
			t.Fatalf("%s %s", op.Op, op.Path)
		}
	}
	return v
}
