package troupe_test

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/TroupesAI/troupe-go"
)

func TestPlayApply(t *testing.T) {
	play, session := readPlay(t, `{"troupe":"0.16","kind":"story",
		"characters":[{"id":"a","name":"Ann","description":"Ann."}],
		"scenarios":[{"id":"s","variables":[
			{"id":"trust","type":"int","per":"cast","initial":50,"description":"d"},
			{"id":"inv","type":"set","per":"*","description":"d"}]}]}`,
		`{"troupe":"0.16","kind":"session","id":"x","scenario":"s","characters":[{"id":"you","name":"Pat","description":"Pat."}]}`,
		`{"id":"1","from":"system","set":{"scene.location":"","scene.present":["a"],"scene.players":[],"state.trust.you":4,"state.inv":{"bag":["coin"]}}}`,
		`{"id":"2","parent":"1","from":"player","char":"you","content":[{"text":"x"}],"set":{"state.trust.a":9,"state.inv":{},"scene.players":["you"]}}`,
		`{"id":"3","parent":"1","from":"model","char":"a","content":[{"text":"x"}],"set":{"scene.present":[]}}`)
	states := map[string]troupe.State{"": play.Initial()}
	for _, m := range session.Messages {
		states[m.ID] = play.Apply(states[m.Parent], &m)
	}
	for _, m := range session.Messages {
		want, err := play.StateAt(m.ID)
		if err != nil {
			t.Fatal(err)
		}
		got := values(states[m.ID])
		if !reflect.DeepEqual(got, values(want)) {
			t.Errorf("message %s: Apply gives %v, StateAt %v", m.ID, got, values(want))
		}
		for key, x := range got {
			if y, ok := states[m.ID].Get(key); !ok || !reflect.DeepEqual(x, y) {
				t.Errorf("message %s: Get(%q) is %v, %v; All yields %v", m.ID, key, y, ok, x)
			}
		}
	}
	bag, _ := states["1"].Get("state.inv")
	bag.(map[string]any)["bag"].([]string)[0] = "torch"
	clear(values(states["1"])["state.inv"].(map[string]any))
	if got, _ := states["1"].Get("state.inv"); !reflect.DeepEqual(got, map[string]any{"bag": []string{"coin"}}) {
		t.Errorf("inventory after changing Get and All results: %v", got)
	}
}

func values(s troupe.State) map[string]any {
	out := map[string]any{}
	for key, x := range s.All() {
		out[key.Name] = x
	}
	return out
}

func TestWithin(t *testing.T) {
	play, s := readPlay(t, `{"troupe":"0.16","kind":"story",
		"worlds":[{"id":"sea","name":"Sea","locations":[{"id":"ship","name":"The Gull"}]}],
		"scenarios":[{"id":"s","worlds":[]}]}`,
		`{"troupe":"0.16","kind":"session","id":"x","scenario":"s","worlds":[{"id":"below","name":"Below","locations":[{"id":"hold","name":"The hold","parent":"ship"}]}]}`,
		`{"id":"1","from":"system","set":{"scene.location":"hold","scene.present":[],"scene.players":[]}}`)
	var names []string
	for _, l := range play.Apply(play.Initial(), &s.Messages[0]).Within() {
		names = append(names, l.Name)
	}
	if !slices.Equal(names, []string{"The hold", "The Gull"}) {
		t.Errorf("locations across documents: %v", names)
	}
}

// One read story serves plays of different sessions at once: the package
// only reads it.
func TestSharedStory(t *testing.T) {
	st, diags, err := troupe.ReadStory(strings.NewReader(`{"troupe":"0.16","kind":"story",
		"worlds":[{"id":"w1","name":"W","locations":[{"id":"a","name":"Old"},{"id":"b","name":"Kept"}]},{"id":"w2","name":"W","description":"d"},{"id":"w3","name":"W","description":"d"}],
		"scenarios":[{"id":"s","worlds":["w1","w2","w3"]}]}`))
	if err != nil || diags != nil {
		t.Fatal(err, diags)
	}
	var wg sync.WaitGroup
	for i := range 4 {
		id := fmt.Sprintf("x%d", i)
		s, diags, err := troupe.ReadSession(strings.NewReader(`{"troupe":"0.16","kind":"session","id":"x","scenario":"s","worlds":[{"id":"` + id + `","name":"X","locations":[{"id":"a","name":"New"}]}]}`))
		if err != nil || diags != nil {
			t.Fatal(err, diags)
		}
		wg.Go(func() {
			for range 100 {
				play, err := troupe.NewPlay(st, s)
				if err != nil {
					t.Error(err)
					return
				}
				w := play.Worlds()
				if len(w) != 4 || w[3].ID != id {
					t.Errorf("session %s: %d worlds", id, len(w))
					return
				}
				if len(w[0].Locations) != 1 || w[0].Locations[0].ID != "b" || len(w[3].Locations) != 1 || w[3].Locations[0].Name != "New" {
					t.Errorf("session %s: story locations %v, session locations %v", id, w[0].Locations, w[3].Locations)
					return
				}
			}
		})
	}
	wg.Wait()
	if locs := st.Worlds[0].Locations; len(locs) != 2 || locs[0].Name != "Old" || locs[1].Name != "Kept" {
		t.Errorf("source story's locations changed: %+v", locs)
	}
}
