package troupe_test

import (
	"encoding/json/jsontext"
	"reflect"
	"testing"

	"github.com/TroupesAI/troupe-go"
)

// Format 11.1 applies the message's changes after player choices, including
// when resolving the text. Neither may change the opening for a second try.
func TestRoot(t *testing.T) {
	play, _ := readPlay(t, `{"troupe":"0.16","kind":"story","scenarios":[{"id":"s","cast":[{"seat":"boss"}],
		"variables":[{"id":"bell","type":"int","by":["player"],"max":10,"description":"d"},{"id":"model","type":"int","description":"d"}],
		"openings":[{"id":"o","set":{"state.bell":3,"scene.present":["guest","you"]},"content":[
			{"text":"{{state.bell}}"},{"speaker":"guest","text":"Hi."},{"speaker":"you","text":"Hello."}]}]},
		{"id":"t","cast":[{"seat":"guest"}]},{"id":"u"}]}`,
		`{"troupe":"0.16","kind":"session","id":"x","scenario":"s","characters":[{"id":"guest","name":"Kim","description":"A visitor."}]}`)
	play.Revision = func(id, ref string) uint64 {
		t.Fatalf("opening requested a live revision for %q %q", id, ref)
		return 0
	}
	choices := map[string]jsontext.Value{"state.bell": jsontext.Value("4")}
	changes := map[string]jsontext.Value{"state.bell": jsontext.Value("5")}
	root, err := play.Root("o", nil, choices, changes, nil)
	if err != nil || root.From != "system" || root.Opening != "o" || len(root.Content) != 1 || root.Content[0].Text != "5" || string(root.Set["state.bell"]) != "5" {
		t.Fatalf("root: %+v, %v", root, err)
	}
	// Both seats are declared in other scenarios. Only the retry fills one.
	if string(root.Set["scene.present"]) != "[]" {
		t.Errorf("vacant seats in root: %+v", root)
	}
	retry, err := play.Root("o", []string{"guest"}, nil, nil, nil)
	if err != nil || len(retry.Content) != 2 || retry.Content[0].Text != "3" || retry.Content[1].Speaker != "guest" || string(retry.Set["scene.present"]) != `["guest"]` {
		t.Fatalf("retry: %+v, %v", retry, err)
	}
	for _, invalid := range []map[string]jsontext.Value{
		{"state.bell": jsontext.Value("11")},
		{"state.model": jsontext.Value("1")},
	} {
		if got, err := play.Root("o", nil, invalid, nil, nil); err == nil || !reflect.DeepEqual(got, troupe.Message{}) {
			t.Errorf("invalid choice %v produced %+v, %v", invalid, got, err)
		}
	}
}
