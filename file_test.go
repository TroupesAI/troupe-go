package troupe_test

import (
	"errors"
	"io"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/TroupesAI/troupe-go"
)

// FileFields yields every field that holds a file, with its pointer and its
// form, and leaves out values of no form, which a story that fails the
// schema can hold.
func TestFileFields(t *testing.T) {
	st := &troupe.Story{
		Cover:      "cover.png",
		Characters: []troupe.Character{{}, {Avatar: "images/kai.png", Images: []troupe.Image{{Src: "images/guard.png"}}}},
		Worlds: []troupe.World{{Locations: []troupe.Location{
			{Image: "data:image/gif;base64,R0lG"}, {Image: "data:text/plain;base64,R0lG"}, {Image: "https://x.test/a b.png"},
		}}},
		Scenarios: []troupe.Scenario{{Openings: []troupe.Opening{{Content: []troupe.Part{
			{Text: "Hi."},
			{Type: "image", Src: "map.webp"},
			{Type: "video", Src: "clip.WEBM"},
			{Type: "audio", Src: "data:audio/mpeg;base64,R0lG"},
		}}}}},
	}
	want := []troupe.FileField{
		{Kind: "image", Pointer: "/cover", Path: "cover.png"},
		{Kind: "image", Pointer: "/characters/1/avatar", Path: "images/kai.png"},
		{Kind: "image", Pointer: "/characters/1/images/0/src", Path: "images/guard.png"},
		{Kind: "image", Pointer: "/worlds/0/locations/0/image", MediaType: "image/gif", Data: []byte("GIF")},
		{Kind: "image", Pointer: "/scenarios/0/openings/0/content/1/src", Path: "map.webp"},
		{Kind: "video", Pointer: "/scenarios/0/openings/0/content/2/src", Path: "clip.WEBM"},
		{Kind: "audio", Pointer: "/scenarios/0/openings/0/content/3/src", MediaType: "audio/mpeg", Data: []byte("GIF")},
	}
	if got := slices.Collect(st.FileFields()); !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}

	session := troupe.Session{
		Header:   troupe.SessionHeader{Characters: []troupe.Character{{Avatar: "same.mp3"}}},
		Messages: []troupe.Message{{Content: []troupe.Part{{Type: "audio", Src: "same.mp3"}}}},
	}
	want = []troupe.FileField{
		{Line: 1, Kind: "image", Pointer: "/characters/0/avatar", Path: "same.mp3"},
		{Line: 2, Kind: "audio", Pointer: "/content/0/src", Path: "same.mp3"},
	}
	if got := slices.Collect(session.FileFields()); !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

// ReplaceFileFields fails, rather than writing a document that doesn't
// conform, for a pointer that names no field that holds a file, or a value
// that holds no file.
func TestReplaceFileFieldsErrors(t *testing.T) {
	doc := []byte(`{"name":"Heist","cover":"a.png","characters":[{"avatar":"b.png"}]}`)
	for _, values := range []map[string]string{
		{"/cover": "c.png", "/avatar": "c.png"},
		{"/characters": "c.png"},
		{"/name": ""},
		{"/cover": "http://x.test/c.png"},
		{"/cover": "data:image/svg+xml;base64,R0lG"},
	} {
		if _, err := troupe.ReplaceFileFields(doc, values); err == nil {
			t.Errorf("%v: no error", values)
		}
	}
	for _, doc := range []string{`{"cover":"a.png"`, `{"cover":"a.png"} {"cover":"b.png"}`} {
		if _, err := troupe.ReplaceFileFields([]byte(doc), map[string]string{"/cover": "c.png"}); err == nil {
			t.Errorf("%s: no error", doc)
		}
	}
}

// A value of "" removes its field with the comma that separated it: an image
// part whole, and an opening's content when no part is left, so the story
// still conforms.
func TestReplaceFileFieldsRemoves(t *testing.T) {
	doc := `{"cover": "a.png", "characters": [{"id": "kai", "avatar": "b.png", "images": [{"src":"guard.webp","tags":["guard"]}], "ext": {"x.y": 1}}],
 "scenarios": [{"id": "s", "openings": [
  {"id": "o", "content": [{"type": "image", "src": "c.png"}, {"type": "image", "src": "d.png"}, {"text": "Hi."}, {"type": "image", "src": "e.png"}]},
  {"id": "p", "content": [{"type": "image", "src": "f.png", "ext": {"x.y": 2}}], "ext": {}}]}]}`
	values := map[string]string{
		"/cover":                                "",
		"/characters/0/avatar":                  "",
		"/characters/0/images/0/src":            "",
		"/scenarios/0/openings/0/content/0/src": "",
		"/scenarios/0/openings/0/content/1/src": "",
		"/scenarios/0/openings/0/content/3/src": "images/e.png",
		"/scenarios/0/openings/1/content/0/src": "",
	}
	want := `{"characters": [{"id": "kai", "ext": {"x.y": 1}}],
 "scenarios": [{"id": "s", "openings": [
  {"id": "o", "content": [{"text": "Hi."}, {"type": "image", "src": "images/e.png"}]},
  {"id": "p", "ext": {}}]}]}`
	got, err := troupe.ReplaceFileFields([]byte(doc), values)
	if err != nil || string(got) != want {
		t.Errorf("got %s, %v\nwant %s", got, err, want)
	}
}

// ReplaceSessionFileFields fails for a line the session hasn't, a pointer of
// no field on its line, and a message left with no content or updates.
func TestReplaceSessionFileFieldsErrors(t *testing.T) {
	fail := errors.New("read failed")
	input := io.MultiReader(strings.NewReader(`{"troupe":`), failing{fail})
	if err := troupe.ReplaceSessionFileFields(io.Discard, input, map[int]map[string]string{1: {"/cover": "x.png"}}); !errors.Is(err, fail) {
		t.Errorf("partial line: %v", err)
	}

	session := `{"troupe":"0.16","kind":"session","id":"chat","scenario":"s","characters":[{"id":"mara","name":"Mara","avatar":"a.png"}]}
{"id":"1","from":"player","set":{"scene.location":"","scene.players":[],"scene.present":[]},"content":[{"type":"image","src":"b.png"}]}
{"id":"2","parent":"1","from":"model","content":[{"type":"image","src":"c.png"},{"type":"audio","src":"d.mp3"}]}
`
	for _, values := range []map[int]map[string]string{
		{4: {"/content/0/src": ""}},
		{0: {"/characters/0/avatar": ""}},
		{1: {"/content/0/src": ""}},
		{2: {"/characters/0/avatar": ""}},
		{3: {"/content/0/src": "", "/content/1/src": ""}},
		{3: {"/content/1/src": "a.mp4"}},
	} {
		if err := troupe.ReplaceSessionFileFields(io.Discard, strings.NewReader(session), values); err == nil {
			t.Errorf("%v: no error", values)
		}
	}
}
