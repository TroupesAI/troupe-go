package troupe_test

import (
	"slices"
	"testing"
)

// An opening can write an unused owner's variable or a key for a seat
// declared in a different scenario. State.All lists only the keys in use.
func TestStateKeys(t *testing.T) {
	play, _ := readPlay(t, `{"troupe":"0.16","kind":"story",
		"characters":[{"id":"k","name":"Kai","description":"Kai.","variables":[{"id":"nerve","type":"int","description":"N."}]}],
		"scenarios":[{"id":"s","cast":[{"seat":"guest"}],"variables":[
			{"id":"trust","type":"int","per":"cast","description":"T."},
			{"id":"bag","type":"bool","per":"*","description":"B."}]},
			{"id":"t"}]}`)
	var keys []string
	for k := range play.StateKeys() {
		name := k.Name
		if k.Variable != nil {
			name += " " + k.Variable.ID + " " + k.Owner
			if k.Key != "" {
				name += " " + k.Key
			}
		}
		keys = append(keys, name)
	}
	want := []string{"scene.location", "scene.present", "state.trust.guest trust s guest", "state.trust.k trust s k", "state.trust.you trust s you", "state.bag bag s", "characters.k.nerve nerve k"}
	if !slices.Equal(keys, want) {
		t.Errorf("state keys: %q, want %q", keys, want)
	}
	keys = nil
	for k := range play.Initial().All() {
		keys = append(keys, k.Name)
	}
	if !slices.Equal(keys, []string{"scene.location", "scene.present", "scene.players", "state.bag"}) {
		t.Errorf("keys in use: %q", keys)
	}
}
