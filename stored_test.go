package troupe_test

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/TroupesAI/troupe-go"
)

// A restored state must be enough to continue a path, including a write for
// a character that joins late, a retired value and the previous turn's clock.
func TestStoreState(t *testing.T) {
	play, s := readPlay(t, `{"troupe":"0.16","kind":"story",
		"characters":[{"id":"a","name":"Ann","description":"Ann."}],
		"scenarios":[{"id":"s","cast":[{"seat":"you"},{"character":"a","spoiler":true}],
			"variables":[{"id":"trust","type":"int","per":"cast","max":3,"description":"d"},{"id":"note","type":"string","description":"d"}],
			"entries":[{"id":"secret","text":"d"}]}]}`,
		`{"troupe":"0.16","kind":"session","id":"x","scenario":"s","characters":[{"id":"you","name":"Pat","description":"Pat."}]}`,
		`{"id":"1","from":"system","set":{"scene.location":"","scene.present":["a"],"scene.players":[],"state.trust.you":7,"state.note":"a\u0000b\u0001c\u00010"},"entries":[{"id":"nul","knownBy":"everyone","text":"\u0000\u0001"}],"drop":["scenarios/s/secret"]}`,
		`{"id":"2","parent":"1","from":"player","char":"you","set":{"scene.players":["you"],"scene.present":[]},"content":[{"text":"x"}]}`,
		`{"id":"3","parent":"2","from":"model","at":"2026-10-17T09:59:00+02:00","content":[{"text":"x"}]}`,
		`{"id":"4","parent":"3","from":"player","char":"you","at":"2026-10-17T10:00:00+02:00","content":[{"text":"x"}]}`,
		`{"id":"5","parent":"4","from":"system","set":{"scene.players":["a","you"]}}`)
	state := play.Initial()
	for _, m := range s.Messages {
		data, err := json.Marshal(state)
		if err != nil || bytes.Contains(data, []byte(`\u0000`)) {
			t.Fatalf("stored state: %s, %v", data, err)
		}
		restored, err := play.UnmarshalState(data)
		if err != nil {
			t.Fatal(err)
		}
		state = play.Apply(restored, &m)
		replayed, err := play.StateAt(m.ID)
		if err != nil || !reflect.DeepEqual(values(state), values(replayed)) {
			t.Fatalf("after %s: got %v, want %v (%v)", m.ID, values(state), values(replayed), err)
		}
	}
	p := play.PointAt(state, nil, "")
	if ok, err := p.Eval("round == 2 && player == 'you' && elapsed == 60 && hour == 10", "scenarios/s"); err != nil || !ok {
		t.Errorf("restored turn: %v, %v", ok, err)
	}
	if got := refs(p.Active(nil, nil)); !slices.Equal(got, []string{"session/nul"}) || len(state.Spoilers()) != 0 {
		t.Errorf("active %v, spoilers %v", got, state.Spoilers())
	}
	if got, _ := state.Get("state.note"); got != "a\x00b\x01c\x010" {
		t.Errorf("restored note: %q", got)
	}
	data, err := state.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		field, replacement string
		format             bool
	}{
		"missing round history": {"roundKey", `null`, true},
		"another version":       {"troupe", `"0.15"`, true},
		"unknown cast member":   {"cast", `["other"]`, false},
		"unknown key":           {"values", `{"state.missing":1}`, false},
		"incompatible value":    {"values", `{"state.note":1}`, false},
	} {
		var v map[string]jsontext.Value
		if err := json.Unmarshal(data, &v); err != nil {
			t.Fatal(err)
		}
		v[c.field] = jsontext.Value(c.replacement)
		edited, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := play.UnmarshalState(edited); err == nil || errors.Is(err, troupe.ErrStateFormat) != c.format {
			t.Errorf("stored state with %s: %v", name, err)
		}
	}
}
