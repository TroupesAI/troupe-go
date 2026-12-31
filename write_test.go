package troupe_test

import (
	"bytes"
	"encoding/json/jsontext"
	"reflect"
	"strings"
	"testing"

	"github.com/TroupesAI/troupe-go"
)

func TestWriteSession(t *testing.T) {
	s := &troupe.Session{
		Header: troupe.SessionHeader{
			ID: "chat", Scenario: "heist", Story: troupe.StoryRef{ID: "book", Version: "2"}, Head: "join",
			Characters: []troupe.Character{{ID: "guest", Name: "Ari", Description: ""}},
		},
		Messages: []troupe.Message{
			{ID: "root", From: "system", Opening: "vault", Set: map[string]jsontext.Value{
				"scene.location": jsontext.Value(`"vault"`),
				"scene.players":  jsontext.Value(`["kai"]`),
				"scene.present":  jsontext.Value(`["kai"]`),
				"state.removed":  jsontext.Value(`8.0`),
			}},
			{
				ID: "whisper", Hidden: new(false), Parent: "root", From: "player", Char: "kai", At: "2026-12-30T23:55:19.12345678901+01:00",
				Content: []troupe.Part{{Text: "{{literal}}", KnownBy: troupe.Audience{"narrator"}}},
				Entries: []troupe.Entry{{ID: "secret", Text: "The passphrase", KnownBy: troupe.Audience{"kai"}}},
			},
			{
				ID: "join", Parent: "whisper", From: "model", Set: map[string]jsontext.Value{"scene.players": jsontext.Value(`["kai","guest"]`)},
				Content: []troupe.Part{{Type: "audio", Src: "voice.mp3", Speaker: "guest", Ext: jsontext.Value(`{"org.test.voice":true}`)}},
			},
			{ID: "retry", Parent: "whisper", From: "model", Drop: []string{"session/secret"}},
		},
	}
	files := []string{"voice.mp3"}
	var first, second bytes.Buffer
	if err := troupe.WriteSession(&first, s, files); err != nil {
		t.Fatal(err)
	}
	got, ds, err := troupe.ReadPackageSession(bytes.NewReader(first.Bytes()), files)
	if err != nil || len(ds) != 0 {
		t.Fatal(err, ds)
	}
	if s.Header.Troupe != "" || string(s.Messages[0].Set["state.removed"]) != "8.0" {
		t.Fatal("export changed the source")
	}
	s.Header.Troupe = troupe.Version
	s.Messages[0].Set["state.removed"] = jsontext.Value("8")
	if !reflect.DeepEqual(got, s) {
		t.Fatalf("read back %+v, want %+v", got, s)
	}
	if err := troupe.WriteSession(&second, got, files); err != nil || !bytes.Equal(first.Bytes(), second.Bytes()) {
		t.Errorf("second export differs: %v", err)
	}
}

// Failures late in a session leave the destination and the record intact.
func TestWriteSessionErrors(t *testing.T) {
	s := &troupe.Session{
		Header: troupe.SessionHeader{ID: "chat", Scenario: "s"},
		Messages: []troupe.Message{
			{ID: "root", From: "system", Set: map[string]jsontext.Value{"scene.location": jsontext.Value(`""`), "scene.present": jsontext.Value("[]"), "scene.players": jsontext.Value("[]")}},
			{ID: "next", Parent: "root", From: "player", Content: []troupe.Part{{Text: "private"}}},
		},
	}
	var out bytes.Buffer
	s.Header.Unknown = jsontext.Value(`{"head":"missing"}`)
	if err := troupe.WriteSession(&out, s, nil); err == nil || out.Len() != 0 {
		t.Errorf("missing head: %v, wrote %d bytes", err, out.Len())
	}
	s.Header.Unknown = nil
	for _, invalid := range []troupe.Message{
		{ID: "next", From: "player", Content: []troupe.Part{{Text: "private"}}, Unknown: jsontext.Value(`{"parent":"missing"}`)},
		{ID: "next", Parent: "missing", From: "player", Content: []troupe.Part{{Text: "private"}}},
		{ID: "next", Parent: "root", From: "player", Content: []troupe.Part{{Type: "audio", Src: "private.mp3"}}},
		{ID: "next", Parent: "root", From: "player", Content: []troupe.Part{{Text: "private"}}, Ext: jsontext.Value(`{"private":1e999}`)},
		{ID: "next", Parent: "root", From: "player"},
	} {
		s.Messages[1] = invalid
		var out bytes.Buffer
		err := troupe.WriteSession(&out, s, nil)
		if err == nil || strings.Contains(err.Error(), "private") || out.Len() != 0 || !reflect.DeepEqual(s.Messages[1], invalid) {
			t.Errorf("invalid message: %v, wrote %d bytes", err, out.Len())
		}
	}
}
