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

func TestLocations(t *testing.T) {
	play, s := readPlay(t, `{"troupe":"0.16","kind":"story",
		"worlds":[
			{"id":"sea","name":"Sea",
				"variables":[{"id":"tide","type":"string","description":"d","initial":"low"}],
				"entries":[{"id":"storm","text":"Storm."}],
				"locations":[
					{"id":"bay","name":"Bay","parent":"port","description":"[{{own.tide}}]"},
					{"id":"port","name":"Old port"},
					{"id":"reef","name":"Reef","parent":"bay"},
					{"id":"ship","name":"The Gull"}]},
			{"id":"coast","name":"Coast","locations":[{"id":"fort","name":"Fort"}]}],
		"scenarios":[{"id":"s","worlds":[]}]}`,
		`{"troupe":"0.16","kind":"session","id":"x","scenario":"s","worlds":[{"id":"coast","name":"New coast",`+
			`"variables":[{"id":"tide","type":"string","description":"d","initial":"high"}],`+
			`"locations":[{"id":"port","name":"New port","parent":"reef","description":"[{{own.tide}}]"}]}]}`,
		`{"id":"1","from":"system","set":{"scene.location":"bay","scene.present":[],"scene.players":[]}}`)
	var all []string
	for l := range play.Locations() {
		all = append(all, l.World.ID+"/"+l.ID)
	}
	if want := []string{"coast/port", "sea/bay", "sea/reef", "sea/ship"}; !slices.Equal(all, want) {
		t.Errorf("locations %v, want %v", all, want)
	}
	p := play.PointAt(play.Initial(), s.Messages, "")
	state := p.State()
	var within []string
	for _, l := range state.Within() {
		within = append(within, l.World.Name+"/"+l.Name+state.Render(l.Description, "worlds/"+l.World.ID, ""))
	}
	if want := []string{"Sea/Bay[]", "New coast/New port[high]", "Sea/Reef"}; !slices.Equal(within, want) {
		t.Errorf("within %v, want %v", within, want)
	}
	if worlds := play.Worlds(); len(worlds) != 1 || worlds[0].ID != "coast" {
		t.Errorf("worlds in use: %v", worlds)
	}
	for owner, e := range p.Applicable() {
		t.Errorf("unexpected entry %s/%s", owner, e.ID)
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
