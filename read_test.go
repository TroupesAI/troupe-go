package troupe_test

import (
	"archive/zip"
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/TroupesAI/troupe-go"
)

// A document that fails the schema still reads, so later checks see it as
// written: a value of the wrong type is absent, not zero, and a list holding
// an item of the wrong type is absent as a whole, so every other item keeps
// its index. What the model holds is what the document says: an integer may
// be written with a zero fraction, a part has only the fields its type
// defines, and ext keeps its bytes as written.
func TestReadStoryModel(t *testing.T) {
	in := `{"troupe":"0.15","kind":"story","name":5,"tags":["a",5],"ext":{"x.y": [1, 2.0]},
		"scenarios":[{"id":"s",
			"entries":[{"id":"e","text":"t","scanDepth":8.0,"chance":"often"}],
			"openings":[{"id":"o","set":{"state.v":1,"state.w":null},
				"content":[{"text":"hi","src":"x.png"},{"type":"image","src":"https://x.test/a.png","text":"no"}]}]}]}`
	st, _, err := troupe.ReadStory(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	eight := 8
	want := &troupe.Story{
		Troupe: "0.15",
		Ext:    jsontext.Value(`{"x.y": [1, 2.0]}`),
		Scenarios: []troupe.Scenario{{
			ID:      "s",
			Entries: []troupe.Entry{{ID: "e", Text: "t", ScanDepth: &eight}},
			Openings: []troupe.Opening{{
				ID:  "o",
				Set: map[string]jsontext.Value{"state.v": jsontext.Value("1")},
				Content: []troupe.Part{
					{Text: "hi"},
					{Type: "image", Src: "https://x.test/a.png"},
				},
			}},
		}},
	}
	if !reflect.DeepEqual(st, want) {
		t.Errorf("got  %+v\nwant %+v", st, want)
	}
}

// A package's sessions are its files anywhere under sessions/, by path, read
// only by ReadSessions, and every diagnostic names the file it is in. Its
// other files, which aren't documents, are listed and open by path, and
// story.json is kept as written. A session that is UNREADABLE fails the whole
// package as ReadSessions reads it, which is then reported with that code only
// (Format 15.2, 15.3).
func TestReadPackage(t *testing.T) {
	header := `{"troupe":"0.15","kind":"session","scenario":"s"}` + "\n"
	message := `{"id":"1","from":"player","content":[{"text":"Hi."}]}`
	story := `{"troupe":"0.15","kind":"story","mystery":1,"scenarios":[{"id":"s"}]}`
	files := map[string]string{
		"story.json":                           story,
		"sessions/a.troupe-session.jsonl":      header + message,
		"sessions/old/b.troupe-session.jsonl":  header + `{"id":"1","from":"player","content":[{"text":"Hi."}],"mystery":1}`,
		"sessions/notes.txt":                   "not a session",
		"elsewhere/stray.troupe-session.jsonl": "not a session either",
	}
	read := func() (*troupe.Package, []troupe.Diagnostic) {
		var buf bytes.Buffer
		w := zip.NewWriter(&buf)
		for name, data := range files {
			f, err := w.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.Write([]byte(data)); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		p, diags, err := troupe.ReadPackage(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
		if err != nil {
			t.Fatal(err)
		}
		return p, diags
	}
	p, diags := read()
	if p == nil {
		t.Fatalf("the package doesn't read: %v", diags)
	}
	sessionPaths := []string{"sessions/a.troupe-session.jsonl", "sessions/old/b.troupe-session.jsonl"}
	if !slices.Equal(p.Sessions, sessionPaths) {
		t.Errorf("sessions %q", p.Sessions)
	}
	storyDiag := troupe.Diagnostic{Code: troupe.CodeUnknownField, File: "story.json", Pointer: "/mystery"}
	if want := []troupe.Diagnostic{storyDiag}; !reflect.DeepEqual(diags, want) {
		t.Errorf("diagnostics %+v, want %+v", diags, want)
	}
	sessions, diags, err := p.ReadSessions()
	if err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(sessions)); !slices.Equal(got, sessionPaths) {
		t.Errorf("read sessions %q", got)
	}
	if want := []troupe.Diagnostic{
		{Code: troupe.CodeUnknownField, File: "sessions/old/b.troupe-session.jsonl", Line: 2, Message: "1", Pointer: "/mystery"},
		storyDiag,
	}; !reflect.DeepEqual(diags, want) {
		t.Errorf("diagnostics with sessions %+v, want %+v", diags, want)
	}
	if string(p.StoryJSON) != story {
		t.Errorf("story.json %q", p.StoryJSON)
	}
	if want := []string{"elsewhere/stray.troupe-session.jsonl", "sessions/notes.txt"}; !slices.Equal(p.Files, want) {
		t.Errorf("files %q, want %q", p.Files, want)
	}
	f, err := p.Open("sessions/notes.txt")
	if err != nil {
		t.Fatal(err)
	}
	if data, err := io.ReadAll(f); err != nil || string(data) != "not a session" {
		t.Errorf("notes.txt %q, %v", data, err)
	}
	if err := f.Close(); err != nil {
		t.Error(err)
	}
	if _, err := p.Open("missing.png"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("opening a missing file: %v", err)
	}

	files["sessions/broken.troupe-session.jsonl"] = header + `{"id":`
	if p, diags = read(); p == nil || !reflect.DeepEqual(diags, []troupe.Diagnostic{storyDiag}) {
		t.Fatalf("with a broken session, the story doesn't read: %+v", diags)
	}
	if sessions, diags, err := p.ReadSessions(); err != nil || sessions != nil || !reflect.DeepEqual(diags, []troupe.Diagnostic{
		{Code: troupe.CodeUnreadable, File: "sessions/broken.troupe-session.jsonl", Line: 2, Pointer: "/id"},
	}) {
		t.Errorf("with a broken session: %v, %v, diagnostics %+v", sessions != nil, err, diags)
	}
}

// A package's story.json, read without the package but with its files'
// paths, reads as ReadPackage reads it: a package path must name one of them.
func TestReadPackageStory(t *testing.T) {
	for _, c := range []struct {
		doc  string
		want []string
	}{
		{
			`{"troupe":"0.15","kind":"story","mystery":1,"cover":"images/cover.png"}`,
			[]string{"UNKNOWN_FIELD story.json /mystery"},
		},
		{
			`{"troupe":"0.15","kind":"story","characters":[{"id":"kai","name":"Kai","description":"A thief.","avatar":"images/kai.png"}]}`,
			[]string{"UNREADABLE story.json /characters/0/avatar"},
		},
	} {
		var buf bytes.Buffer
		w := zip.NewWriter(&buf)
		for name, data := range map[string]string{"story.json": c.doc, "images/cover.png": "PNG"} {
			f, err := w.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.Write([]byte(data)); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		p, pdiags, err := troupe.ReadPackage(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
		if err != nil {
			t.Fatal(err)
		}
		var fromPackage *troupe.Story
		if p != nil {
			fromPackage = p.Story
		}

		st, diags, err := troupe.ReadPackageStory(strings.NewReader(c.doc), []string{"images/cover.png"})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(st, fromPackage) {
			t.Errorf("%s: got  %+v\nReadPackage %+v", c.doc, st, fromPackage)
		}
		if !reflect.DeepEqual(diags, pdiags) {
			t.Errorf("%s: diagnostics %+v\nReadPackage %+v", c.doc, diags, pdiags)
		}
		var got []string
		for _, d := range diags {
			got = append(got, string(d.Code)+" "+d.File+" "+d.Location())
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: diagnostics %q, want %q", c.doc, got, c.want)
		}
	}
}

// A package's story.json is judged whatever other entries break, so another
// entry's failure of section 12.3, here two names equal but for case, doesn't
// hide its version (Format 15.3).
func TestReadPackageWhole(t *testing.T) {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, name := range []string{"a.txt", "A.txt"} {
		if _, err := w.Create(name); err != nil {
			t.Fatal(err)
		}
	}
	f, err := w.Create("story.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte(`{"troupe":"0.16","kind":"story"}`)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	_, diags, err := troupe.ReadPackage(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if err := compareCodes(diags, []string{"UNREADABLE", "UNSUPPORTED_VERSION"}); err != nil {
		t.Error(err)
	}
}

// A ZIP name starting with a drive letter is absolute, which breaks section
// 12.3, while another name with a colon is only outside the path grammar,
// and no file of the package.
func TestReadDriveLetter(t *testing.T) {
	for name, unreadable := range map[string]bool{"C:x": true, "c:x": true, "1:x": false, "-:x": false} {
		diags, err := pkg(func(w *zip.Writer) {
			if _, err := w.Create(name); err != nil {
				panic(err)
			}
		})()
		if err != nil {
			t.Fatal(err)
		}
		if got := len(diags) > 0; got != unreadable {
			t.Errorf("%s: diagnostics %q", name, locations(diags))
		}
	}
}

// Every entry of a clash is reported, whatever the entries' order: two names
// where one followed by / starts the other, compared ASCII
// case-insensitively, but not a name that only sorts between them (Format
// 12.3).
func TestReadClashes(t *testing.T) {
	diags, err := pkg(func(w *zip.Writer) {
		for _, name := range []string{"x/Y/z", "x/y-z", "X/y"} {
			if _, err := w.Create(name); err != nil {
				panic(err)
			}
		}
	})()
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	for _, d := range diags {
		files = append(files, d.File)
	}
	if want := []string{"X/y", "x/Y/z"}; !reflect.DeepEqual(files, want) {
		t.Errorf("got %v, want %v", files, want)
	}
}

// Reading stops at each limit of Format 14 that the conformance suite has no
// case for, so hostile input can't make it do unbounded work, and a package
// fails at an entry whose data doesn't match its checksum, which Package.Open
// and Package.ReadSessions then rely on.
func TestReadLimits(t *testing.T) {
	entries := func(n int) string {
		es := make([]string, n)
		for i := range es {
			es[i] = fmt.Sprintf(`{"id":"e%d","text":""}`, i)
		}
		return strings.Join(es, ",")
	}
	story := func(scenario string) func() ([]troupe.Diagnostic, error) {
		return func() ([]troupe.Diagnostic, error) {
			_, d, err := troupe.ReadStory(strings.NewReader(`{"troupe":"0.15","kind":"story","scenarios":[{"id":"s",` + scenario + `}]}`))
			return d, err
		}
	}
	session := func(lines ...string) func() ([]troupe.Diagnostic, error) {
		return func() ([]troupe.Diagnostic, error) {
			header := `{"troupe":"0.15","kind":"session","scenario":"s"}`
			_, d, err := troupe.ReadSession(strings.NewReader(header + "\n" + strings.Join(lines, "\n")))
			return d, err
		}
	}
	messages := make([]string, 100_001)
	for i := range messages {
		messages[i] = fmt.Sprintf(`{"id":"m%d","from":"player","content":[{"text":""}]}`, i)
	}
	characters := make([]string, 257)
	for i := range characters {
		characters[i] = fmt.Sprintf(`{"id":"c%d","name":"C","description":""}`, i)
	}
	variables := make([]string, 1001)
	for i := range variables {
		variables[i] = fmt.Sprintf(`{"id":"v%d","type":"bool","description":"d"}`, i)
	}
	root := `{"id":"r","from":"player","content":[{"text":""}]}`
	tests := []struct {
		name       string
		read       func() ([]troupe.Diagnostic, error)
		unreadable bool
	}{
		{"a story over 32 MiB", func() ([]troupe.Diagnostic, error) {
			_, d, err := troupe.ReadStory(io.MultiReader(strings.NewReader(`{"troupe":"0.15","kind":"story"}`), spaces{}))
			return d, err
		}, true},
		// Past its header, a session of another version is judged only by
		// its size, and one over it is UNREADABLE alone (Format 15.3).
		{"100,001 lines, one empty, after a header of another version", func() ([]troupe.Diagnostic, error) {
			lines := append([]string{`{"troupe":"0.16","kind":"session"}`, ""}, messages[1:]...)
			_, d, err := troupe.ReadSession(strings.NewReader(strings.Join(lines, "\n")))
			return d, err
		}, false},
		{"a session of another version over 256 MiB", func() ([]troupe.Diagnostic, error) {
			_, d, err := troupe.ReadSession(io.MultiReader(strings.NewReader(`{"troupe":"0.16","kind":"session"}`+"\n"), blankLines{}))
			return d, err
		}, true},
		{"10,000 entries", story(`"entries":[` + entries(10_000) + `]`), false},
		{"10,001 entries", story(`"entries":[` + entries(10_001) + `]`), true},
		{"1,001 variables", story(`"variables":[` + strings.Join(variables, ",") + `]`), true},
		{"a text over 1 MiB", story(`"entries":[{"id":"e","text":"` + strings.Repeat("a", 1<<20+1) + `"}]`), true},
		{"256 members of a scenario's cast", story(`"cast":[` + strings.Repeat(`{},`, 255) + `{}]`), false},
		{"257 members of a scenario's cast", story(`"cast":[` + strings.Repeat(`{},`, 256) + `{}]`), true},
		{"257 characters a session adds", func() ([]troupe.Diagnostic, error) {
			header := `{"troupe":"0.15","kind":"session","scenario":"s","characters":[` + strings.Join(characters, ",") + `]}`
			_, d, err := troupe.ReadSession(strings.NewReader(header))
			return d, err
		}, true},
		// A limit counts the document as written, items of the wrong type
		// included (Format 15.3).
		{"257 characters a session adds, one not an object", func() ([]troupe.Diagnostic, error) {
			header := `{"troupe":"0.15","kind":"session","scenario":"s","characters":[` + strings.Join(characters[1:], ",") + `,5]}`
			_, d, err := troupe.ReadSession(strings.NewReader(header))
			return d, err
		}, true},
		{"100,001 messages", session(messages...), true},
		{"10,001 session entries on a path", session(
			root,
			`{"id":"a","parent":"r","from":"player","content":[{"text":""}],"entries":[`+entries(6000)+`]}`,
			`{"id":"b","parent":"a","from":"player","content":[{"text":""}],"entries":[`+strings.ReplaceAll(entries(4001), `"e`, `"f`)+`]}`,
		), true},
		// A message without an ID fails the schema, but roots stay roots.
		{"10,000 session entries on each root, one root without an ID", session(
			`{"from":"player","content":[{"text":""}],"entries":[`+entries(6000)+`]}`,
			`{"id":"b","from":"player","content":[{"text":""}],"entries":[`+strings.ReplaceAll(entries(4001), `"e`, `"f`)+`]}`,
		), false},
		{"10,000 session entries on each branch", session(
			root,
			`{"id":"a","parent":"r","from":"player","content":[{"text":""}],"entries":[`+entries(6000)+`]}`,
			`{"id":"b","parent":"r","from":"player","content":[{"text":""}],"entries":[`+strings.ReplaceAll(entries(6000), `"e`, `"f`)+`]}`,
			// The latest entry per ID counts once.
			`{"id":"c","parent":"b","from":"player","content":[{"text":""}],"entries":[`+strings.ReplaceAll(entries(4000), `"e`, `"f`)+`]}`,
		), false},
		{"10,001 ZIP entries", pkg(func(w *zip.Writer) {
			for i := range 10_001 {
				if _, err := w.Create(fmt.Sprintf("f%d", i)); err != nil {
					panic(err)
				}
			}
		}), true},
		{"an unpacked size over 512 MiB", pkg(func(w *zip.Writer) {
			h := &zip.FileHeader{Name: "big", Method: zip.Store, UncompressedSize64: 512<<20 + 1}
			if _, err := w.CreateRaw(h); err != nil {
				panic(err)
			}
		}), true},
		{"a session whose data doesn't match its checksum", pkg(func(w *zip.Writer) {
			data := `{"troupe":"0.15","kind":"session","scenario":"s"}`
			h := &zip.FileHeader{Name: "sessions/a.troupe-session.jsonl", Method: zip.Store, CRC32: 1, CompressedSize64: uint64(len(data)), UncompressedSize64: uint64(len(data))}
			f, err := w.CreateRaw(h)
			if err != nil {
				panic(err)
			}
			if _, err := f.Write([]byte(data)); err != nil {
				panic(err)
			}
		}), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			diags, err := tt.read()
			if err != nil {
				t.Fatal(err)
			}
			if unreadable := len(diags) > 0 && diags[0].Code == troupe.CodeUnreadable; unreadable != tt.unreadable || len(diags) > 1 {
				t.Errorf("diagnostics %q", locations(diags))
			}
		})
	}
}

// A reader that fails is an error, not an UNREADABLE.
func TestReadErrors(t *testing.T) {
	fail := errors.New("broken")
	if _, _, err := troupe.ReadStory(io.MultiReader(strings.NewReader("{"), failing{fail})); !errors.Is(err, fail) {
		t.Errorf("ReadStory: %v", err)
	}
	if _, _, err := troupe.ReadSession(failing{fail}); !errors.Is(err, fail) {
		t.Errorf("ReadSession: %v", err)
	}
	if _, _, err := troupe.ReadPackage(failing{fail}, 100); !errors.Is(err, fail) {
		t.Errorf("ReadPackage: %v", err)
	}
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, data := range map[string]string{
		"story.json":                      `{"troupe":"0.15","kind":"story"}`,
		"sessions/a.troupe-session.jsonl": `{"troupe":"0.15","kind":"session","scenario":"s"}`,
	} {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r := &breaking{r: bytes.NewReader(buf.Bytes())}
	p, diags, err := troupe.ReadPackage(r, int64(buf.Len()))
	if p == nil || err != nil {
		t.Fatal(err, diags)
	}
	r.err = fail
	if _, _, err := p.ReadSessions(); !errors.Is(err, fail) {
		t.Errorf("ReadSessions: %v", err)
	}
}

func locations(diags []troupe.Diagnostic) []string {
	var out []string
	for _, d := range diags {
		out = append(out, string(d.Code)+" "+d.Location())
	}
	return out
}

// pkg returns a reading of the package that write makes, with a story.json.
func pkg(write func(*zip.Writer)) func() ([]troupe.Diagnostic, error) {
	return func() ([]troupe.Diagnostic, error) {
		var buf bytes.Buffer
		w := zip.NewWriter(&buf)
		f, err := w.Create("story.json")
		if err != nil {
			return nil, err
		}
		if _, err := f.Write([]byte(`{"troupe":"0.15","kind":"story"}`)); err != nil {
			return nil, err
		}
		write(w)
		if err := w.Close(); err != nil {
			return nil, err
		}
		_, d, err := troupe.ReadPackage(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
		return d, err
	}
}

// blankLines is endless lines of spaces, which no session of this version
// holds.
type blankLines struct{}

func (blankLines) Read(p []byte) (int, error) {
	n, _ := spaces{}.Read(p)
	p[n-1] = '\n'
	return n, nil
}

// spaces is endless JSON whitespace.
type spaces struct{}

func (spaces) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = ' '
	}
	return len(p), nil
}

type failing struct{ err error }

// breaking reads r until err is set, and then fails with it.
type breaking struct {
	r   io.ReaderAt
	err error
}

func (b *breaking) ReadAt(p []byte, off int64) (int, error) {
	if b.err != nil {
		return 0, b.err
	}
	return b.r.ReadAt(p, off)
}

func (f failing) Read([]byte) (int, error)          { return 0, f.err }
func (f failing) ReadAt([]byte, int64) (int, error) { return 0, f.err }

// The image formats and base64 of a data: URI are matched without the
// schema's own pattern, so they are judged here as it judges them (Format
// 12.2).
func TestReadImageData(t *testing.T) {
	for _, c := range []struct {
		uri   string
		valid bool
	}{
		{"data:image/png;base64,AAAA", true},
		{"data:image/avif;base64,AAAAab+/", true},
		{"data:image/webp;base64,AAAAAA==", true},
		{"data:image/gif;base64,AAA=", true},
		{"data:image/png;base64,", false},
		{"data:image/png;base64,AAAAA", false},
		{"data:image/png;base64,AA=", false},
		{"data:image/png;base64,A===", false},
		{"data:image/png;base64,====", false},
		{"data:image/png;base64,AA=A", false},
		{"data:image/png;base64,AA==AAAA", false},
		{"data:image/png;base64,AA-_", false},
		{`data:image/png;base64,AAA\n`, false},
		{"data:image/svg+xml;base64,AAAA", false},
		{"xdata:image/png;base64,AAAA", false},
	} {
		_, diags, err := troupe.ReadStory(strings.NewReader(`{"troupe":"0.15","kind":"story","cover":"` + c.uri + `"}`))
		if err != nil {
			t.Fatal(err)
		}
		if valid := diags == nil; valid != c.valid {
			t.Errorf("%s: %v, want valid %v", c.uri, diags, c.valid)
		}
	}
}

// A string holding a noncharacter, however it is written, isn't I-JSON
// (Format 2.2), while the characters around those are.
func TestReadNoncharacters(t *testing.T) {
	for _, c := range []struct {
		name  string
		valid bool
	}{
		{"\ufdcf\ufdf0\uffef\ufffd\U0001fffd\U0010fffd", true},
		{"a\ufdd0", false},
		{"\ufdef", false},
		{"é\ufffe", false},
		{`\uffff`, false},
		{"\U0001fffe", false},
		{"\U0010ffff", false},
	} {
		st, _, err := troupe.ReadStory(strings.NewReader(`{"troupe":"0.15","kind":"story","name":"` + c.name + `"}`))
		if err != nil {
			t.Fatal(err)
		}
		if valid := st != nil; valid != c.valid {
			t.Errorf("%+q: valid %v, want %v", c.name, valid, c.valid)
		}
	}
}
