package troupe_test

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io/fs"
	"strings"
	"testing"

	"github.com/TroupesAI/troupe-go"
)

// Rewriting keeps the examples' JSON values, including nested extensions
// (Format 15.1).
func TestMarshalModel(t *testing.T) {
	stories := map[string][]byte{"every field": []byte(`{"$schema":"https://x.test/s.json","troupe":"0.16","kind":"story","ext":{"a.b":1},
		"characters":[{"id":"kai","name":"Kai","description":"d","examples":[[{"speaker":"player","text":"Hi.","ext":{"a.b":2}}]],"ext":{"a.b":3}}],
		"worlds":[{"id":"w","name":"W","locations":[{"id":"l","name":"L","image":"data:image/png;base64,AA==","ext":{"a.b":4}}],
			"variables":[{"id":"rain","type":"bool","description":"d"}],"ext":{"a.b":5}}],
		"scenarios":[{"id":"s","name":"S","tagline":"T","mode":"narrator","narratorName":"the Chorus","worlds":["w"],
			"cast":[{"character":"kai","player":true,"spoiler":true,"ext":{"a.b":6}}],
			"openings":[{"id":"o","name":"O","content":[{"text":"x","knownBy":["kai"],"ext":{"a.b":7}},
				{"type":"image","src":"data:image/png;base64,AA==","alt":"A","ext":{"a.b":12}}],"ext":{"a.b":8}}],
			"entries":[{"id":"e","text":"t","title":"E","retrievable":true,"chance":0.1,"disabled":false,"ext":{"a.b":9}}],
			"variables":[{"id":"v","type":"bool","description":"d","by":[],"ext":{"a.b":10}}],"ext":{"a.b":11}},
			{"id":"empty","worlds":[]}]}`)}
	for _, name := range []string{"elena.troupe.json", "mira.troupe.json", "lantern-heist/story.json"} {
		data, err := fs.ReadFile(spec, "examples/"+name)
		if err != nil {
			t.Fatal(err)
		}
		stories[name] = data
	}
	for name, data := range stories {
		st, diags, err := troupe.ReadPackageStory(bytes.NewReader(data), []string{"cover.webp", "elena.webp", "kai.webp", "kai-guard.webp"})
		if err != nil || diags != nil {
			t.Fatal(name, err, diags)
		}
		if same, err := sameJSON(st, data); err != nil || !same {
			t.Errorf("%s marshals as different JSON: %v", name, err)
		}
		first, err := json.Marshal(st)
		if err != nil {
			t.Fatal(err)
		}
		for range 20 {
			if again, _ := json.Marshal(st); !bytes.Equal(again, first) {
				t.Errorf("%s marshals as different bytes", name)
				break
			}
		}
	}

	example, err := fs.ReadFile(spec, "examples/lantern-heist/session.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"the example session": example,
		"every field": []byte(`{"$schema":"https://x.test/h.json","troupe":"0.16","kind":"session","id":"run","name":"N","story":{"id":"abc","name":"A","version":"First"},"note":"n","scenario":"s","worlds":[{"id":"x","name":"X"}],"ext":{"a.b":2}}
{"id":"1","from":"player","content":[{"text":"x","ext":{"a.b":3}}],"set":{"scene.location":"","scene.present":[],"scene.players":[],"state.v":true},"drop":["session/b"],"hidden":true,"ext":{"a.b":5}}`),
	} {
		s, diags, err := troupe.ReadPackageSession(bytes.NewReader(data), []string{"kai-guard.webp", "elena.webp", "kai.webp", "cover.webp"})
		if err != nil || diags != nil {
			t.Fatal(name, err, diags)
		}
		lines := strings.Split(strings.TrimSpace(string(data)), "\n")
		values := []any{s.Header}
		for _, m := range s.Messages {
			values = append(values, m)
		}
		for i, v := range values {
			if same, err := sameJSON(v, []byte(lines[i])); err != nil || !same {
				out, _ := json.Marshal(v)
				t.Errorf("%s, line %d marshals as %s: %v", name, i+1, out, err)
			}
		}
	}
}

func TestMarshalStoryInvalidExtension(t *testing.T) {
	for _, ext := range []string{`{"private":1e999}`, `{"private":1,"private":2}`, `{"x":"\uprivate"}`} {
		st := troupe.Story{Ext: jsontext.Value(ext)}
		if _, err := st.MarshalJSON(); err == nil || strings.Contains(err.Error(), "priv") {
			t.Errorf("invalid extension: %v", err)
		}
	}
}

// A session's head defaults to its last message line (Format 11).
func TestSessionHead(t *testing.T) {
	messages := []troupe.Message{{ID: "1"}, {ID: "2"}}
	for _, c := range []struct {
		name    string
		session troupe.Session
		want    string
	}{
		{"the header's head", troupe.Session{Header: troupe.SessionHeader{Head: "1"}, Messages: messages}, "1"},
		{"the last message line", troupe.Session{Messages: messages}, "2"},
		{"no messages", troupe.Session{}, ""},
	} {
		if got := c.session.Head(); got != c.want {
			t.Errorf("%s: Head() = %q, want %q", c.name, got, c.want)
		}
	}
}
