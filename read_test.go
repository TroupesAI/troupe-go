package troupe_test

import (
	"archive/zip"
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/TroupesAI/troupe-go"
)

// A malformed list item must leave every other item at its original
// index for independent diagnostics (Format 15.3).
func TestReadStoryModel(t *testing.T) {
	in := `{"troupe":"0.16","kind":"story","name":5,"tags":["a",5],"ext":{"x.y": [1, 2.0]},
		"scenarios":[null,{"id":"s",
			"entries":[{"id":"e","text":"t","priority":8.0,"chance":"often","knownBy":["ghost","player","char"]}],
			"openings":[{"id":"o","set":{"state.v":1,"state.w":null},
				"content":[{"text":"hi","src":"x.png"},{"type":"image","src":"data:image/png;base64,AAAA","text":"no"}]}]}]}`
	st, ds, err := troupe.ReadStory(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	got := locations(ds)
	for _, d := range []string{
		"SCHEMA /scenarios/0",
		"UNKNOWN_REFERENCE /scenarios/1/entries/0/knownBy/0",
		"SCHEMA /scenarios/1/entries/0/knownBy/1",
		"SCHEMA /scenarios/1/entries/0/knownBy/2",
	} {
		if !slices.Contains(got, d) {
			t.Errorf("missing %s in %v", d, got)
		}
	}
	eight := 8
	want := &troupe.Story{
		Troupe: "0.16",
		Tags:   []string{"a", ""},
		Ext:    jsontext.Value(`{"x.y": [1, 2.0]}`),
		Scenarios: []troupe.Scenario{{}, {
			ID:      "s",
			Entries: []troupe.Entry{{ID: "e", Text: "t", Priority: &eight, KnownBy: troupe.Audience{"ghost", "player", "char"}}},
			Openings: []troupe.Opening{{
				ID:  "o",
				Set: map[string]jsontext.Value{"state.v": jsontext.Value("1")},
				Content: []troupe.Part{
					{Text: "hi"},
					{Type: "image", Src: "data:image/png;base64,AAAA"},
				},
			}},
		}},
	}
	if !reflect.DeepEqual(st, want) {
		t.Errorf("got  %+v\nwant %+v", st, want)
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
			`{"troupe":"0.16","kind":"story","mystery":1,"cover":"images/cover.png"}`,
			[]string{"SCHEMA story.json /mystery"},
		},
		{
			`{"troupe":"0.16","kind":"story","characters":[{"id":"kai","name":"Kai","description":"A thief.","avatar":"images/kai.png"}]}`,
			[]string{"UNREADABLE story.json /characters/0/avatar"},
		},
		{
			`{"troupe":"0.16","kind":"story","scenarios":[` + strings.Repeat(`{},`, 100) +
				`{"openings":[{"content":[{"type":"image","src":"missing.png"}]}]}]}`,
			[]string{"UNREADABLE story.json /scenarios/100/openings/0/content/0/src"},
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

// The file size alone bounds the message count. The session entry limit
// counts every addition across branches, including replacements (Format 14).
func TestReadLimits(t *testing.T) {
	t.Parallel()
	header := `{"troupe":"0.16","kind":"session","id":"chat","scenario":"s"}` + "\n"
	root := `{"id":"r","from":"system","set":{"scene.location":"","scene.players":[],"scene.present":[]}}` + "\n"
	var chat strings.Builder
	chat.WriteString(header + root)
	for i := range 100_000 {
		fmt.Fprintf(&chat, `{"id":"%d","parent":"r","from":"model","content":[{"text":"Hi"}]}`+"\n", i)
	}
	if s, ds, err := troupe.ReadSession(strings.NewReader(chat.String())); err != nil || len(ds) != 0 || s.Head() != "99999" {
		t.Fatalf("over 100,000 messages: %v, %v", ds, err)
	}
	chat.Reset()
	chat.WriteString(header + root)
	batch := make([]string, 1_000)
	for i := range batch {
		batch[i] = fmt.Sprintf(`{"id":"e%d","text":"","knownBy":"everyone"}`, i)
	}
	entries := strings.Join(batch, ",")
	for i := range 100 {
		fmt.Fprintf(&chat, `{"id":"%d","parent":"r","from":"system","entries":[%s]}`+"\n", i, entries)
	}
	fmt.Fprintf(&chat, `{"id":"next","parent":"99","from":"system","entries":[%s]}`, batch[0])
	if _, ds, err := troupe.ReadSession(strings.NewReader(chat.String())); err != nil || !slices.Equal(locations(ds), []string{"SCHEMA message:next/entries"}) {
		t.Errorf("100,001 additions: %v, %v", ds, err)
	}
}

// Variable counts span all owners. Reordering the
// document's fields must leave the same draft and locations (Format 14).
func TestReadOwnerLimit(t *testing.T) {
	var vars []string
	for i := range 1000 {
		vars = append(vars, fmt.Sprintf(`{"id":"v%d","type":"int","description":"x"}`, i))
	}
	const prefix = `{"troupe":"0.16","kind":"story",`
	characters := `"characters":[{"id":"c","name":"x","description":"x","variables":[` + vars[0] + `]}]`
	scenarios := `"scenarios":[{"id":"s","variables":[` + strings.Join(vars, ",") + `]}]`
	for _, fields := range []string{scenarios + "," + characters, characters + "," + scenarios} {
		st, ds, err := troupe.ReadStory(strings.NewReader(prefix + fields + "}"))
		if err != nil || !slices.Equal(locations(ds), []string{"SCHEMA /scenarios/0/variables"}) ||
			len(st.Characters[0].Variables) != 1 || len(st.Scenarios[0].Variables) != 999 {
			t.Fatal(err, ds)
		}
	}
}

// Each {} breaks several keywords at one place, which is one failure, so a
// report stops only once it holds 1,000 lines of them (Format 15.3).
func TestReadFailureLimit(t *testing.T) {
	for lines, incomplete := range map[int]bool{1_000: false, 1_001: true} {
		in := `{"troupe":"0.16","kind":"session","id":"chat","scenario":"s"}` + strings.Repeat("\n{}", lines)
		_, ds, err := troupe.ReadSession(strings.NewReader(in))
		if err != nil || len(ds) != 1_000 {
			t.Fatalf("%d lines: %d diagnostics, %v", lines, len(ds), err)
		}
		if last := ds[999]; last.Line != 1_001 || last.Incomplete != incomplete || ds[998].Incomplete {
			t.Errorf("%d lines: last diagnostic %+v, want incomplete %v", lines, last, incomplete)
		}
	}

	// Only a newer minor ignores an unknown member before judging
	// whether the story reference is empty (Format 13).
	in := `{"troupe":"0.16","kind":"session","id":"chat","scenario":"s","story":{"future":0}}` + strings.Repeat("\n{}", 999)
	_, ds, err := troupe.ReadSession(strings.NewReader(in))
	if err != nil || len(ds) != 1000 || incomplete(ds) || ds[0].Pointer != "/story/future" {
		t.Errorf("unknown story field: %d diagnostics, incomplete %v, %v", len(ds), incomplete(ds), err)
	}
}

func TestReadIndependentFailures(t *testing.T) {
	vars := make([]string, 501)
	for i := range vars {
		vars[i] = fmt.Sprintf(`{"id":"a%d","type":"int","description":"x","initial":1.5}`, i)
	}
	doc := `{"troupe":"0.16","kind":"story","scenarios":[{"id":"s","variables":[` + strings.Join(vars, ",") + `]}]}`
	valid := strings.ReplaceAll(doc, "1.5", "1")
	if _, ds, err := troupe.ReadStory(strings.NewReader(valid)); err != nil || len(ds) > 0 {
		t.Fatal(err, ds)
	}
	for field, broken := range map[string]string{
		"initial":          doc,
		"type":             strings.ReplaceAll(valid, `"int"`, `"integer"`),
		"initialFor/if":    strings.ReplaceAll(doc, `"initial":1.5`, `"per":"cast","initialFor":{"if":false}`),
		"initial/bad\nkey": strings.ReplaceAll(doc, `"initial":1.5`, `"per":"*","initial":{"bad\nkey":false}`),
	} {
		st, ds, err := troupe.ReadStory(strings.NewReader(broken))
		if err != nil || st == nil || len(ds) != len(vars) || incomplete(ds) {
			t.Fatalf("%s: %d diagnostics, incomplete %v, %v", field, len(ds), incomplete(ds), err)
		}
		for i, d := range ds {
			if d.Code != troupe.CodeSchema || d.Pointer != fmt.Sprintf("/scenarios/0/variables/%d/%s", i, field) {
				t.Fatalf("%s %d: %+v", field, i, d)
			}
		}
	}

	// A legal but unknown cast ID and its bad value share a pointer.
	_, ds, err := troupe.ReadStory(strings.NewReader(`{"troupe":"0.16","kind":"story","scenarios":[{"id":"s","variables":[
		{"id":"a","type":"int","description":"x","min":2,"max":1,"per":"cast","initialFor":{"ghost":false,"you":1}},
		{"id":"b","type":"enum","description":"x","initial":false}]}]}`))
	if err != nil || !slices.Equal(locations(ds), []string{
		"INVALID_VALUE /scenarios/0/variables/0/initialFor/ghost",
		"UNKNOWN_REFERENCE /scenarios/0/variables/0/initialFor/ghost",
		"INVALID_VALUE /scenarios/0/variables/0/min",
		"SCHEMA /scenarios/0/variables/1",
		"INVALID_VALUE /scenarios/0/variables/1/initial",
	}) {
		t.Error(err, ds)
	}

	_, ds, err = troupe.ReadStory(strings.NewReader(`{"troupe":"0.16","kind":"story","scenarios":[{"id":"s","variables":[
		{"id":"a","type":"set","description":"x","per":"*","values":["ok"],"initialFor":{"you":{"bad\nkey":["no"]}}}]}]}`))
	if err != nil || !slices.Equal(locations(ds), []string{
		"SCHEMA /scenarios/0/variables/0/initialFor/you",
		"SCHEMA /scenarios/0/variables/0/per",
	}) {
		t.Error(err, ds)
	}

	_, ds, err = troupe.ReadSession(strings.NewReader(`{"troupe":"0.16","kind":"session","id":"x","scenario":"s"}
{"id":"r","from":"system","set":{"scene.location":"","scene.present":[],"scene.players":[],"state.a":["a","a",""]}}`))
	if err != nil || !slices.Equal(locations(ds), []string{"SCHEMA message:r/set/state.a", "SCHEMA message:r/set/state.a/2"}) {
		t.Error(err, ds)
	}

	_, ds, err = troupe.ReadStory(strings.NewReader(`{"troupe":"0.16","kind":"story","scenarios":[{"id":"s",
		"openings":[{"id":"o","set":{"characters.you.x":{"bag":[` + strings.Repeat("0,", 256) + `0]},"state.missing":1}}]}]}`))
	if err != nil || !slices.Equal(locations(ds), []string{
		"SCHEMA /scenarios/0/openings/0/set/characters.you.x",
		"UNKNOWN_REFERENCE /scenarios/0/openings/0/set/state.missing",
	}) {
		t.Error(err, ds)
	}
}

// A document with many times the failures a report holds takes about the
// memory of a conforming one to read, and gives the same report each time
// (Format 15.3).
func TestReadManyFailures(t *testing.T) {
	many := func(n int, item string) string {
		items := make([]string, n)
		for i := range items {
			items[i] = strings.ReplaceAll(item, "#", fmt.Sprint(i))
		}
		return strings.Join(items, ",")
	}
	story := func(members string) string { return `{"troupe":"0.16","kind":"story",` + members + `}` }
	entries := func(member, item string) string {
		return story(`"characters":[{"id":"kai","name":"Kai","description":""}],"scenarios":[{"id":"s","entries":[` +
			many(10, `{"id":"e#","text":"","`+member+`":[`+strings.TrimSuffix(strings.Repeat(item+",", 1_000), ",")+`]}`) + `]}]`)
	}
	set := func(member string) string {
		return `{"troupe":"0.16","kind":"session","id":"chat","scenario":"s"}` + "\n" +
			`{"id":"r","from":"system","set":{"scene.location":"","scene.players":[],"scene.present":[],` + many(10_000, member) + `}}`
	}
	opening := func(variable string) string {
		keys := make([]string, 100)
		for i := range keys {
			keys[i] = many(100, fmt.Sprintf(`"state.%s%d.s#":0`, variable, i))
		}
		return story(`"scenarios":[{"id":"s","cast":[` + many(100, `{"seat":"s#"}`) +
			`],"variables":[` + many(100, `{"id":"a#","type":"int","per":"cast","description":"x"}`) +
			`],"openings":[{"id":"o","set":{` + strings.Join(keys, ",") + `}}]}]`)
	}
	inventory := func(item string) string {
		return story(`"scenarios":[{"id":"s","variables":[{"id":"v","type":"set","per":"*","description":"x","initial":{` +
			many(256, `"k#":[`+many(256, item)+`]`) + `}}]}]`)
	}
	read := func(doc string) ([]troupe.Diagnostic, uint64) {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		var ds []troupe.Diagnostic
		var err error
		if strings.Contains(doc, "\n") {
			_, ds, err = troupe.ReadSession(strings.NewReader(doc))
		} else {
			_, ds, err = troupe.ReadStory(strings.NewReader(doc))
		}
		runtime.ReadMemStats(&after)
		if err != nil {
			t.Fatal(err)
		}
		return ds, after.TotalAlloc - before.TotalAlloc
	}
	for _, c := range []struct{ name, failing, conforming string }{
		{"list items", entries("keywords", `0`), entries("keywords", `"a"`)},
		{"names", story(`"ext":{` + many(10_000, `"A#":0`) + `}`), story(`"ext":{` + many(10_000, `"a#":0`) + `}`)},
		{"state values", set(`"state.a#":null`), set(`"state.a#":0`)},
		{"references", entries("knownBy", `"kay"`), entries("knownBy", `"kai"`)},
		{"state keys", opening("b"), opening("a")},
		{"inventory", inventory(`""`), inventory(`"#"`)},
	} {
		first, _ := read(c.failing)
		again, failing := read(c.failing)
		ds, conforming := read(c.conforming)
		if len(first) != 1_000 || !first[999].Incomplete || len(ds) > 0 {
			t.Errorf("%s: %d diagnostics, and %v for a conforming document", c.name, len(first), locations(ds))
		}
		if !slices.Equal(first, again) {
			t.Errorf("%s: read again, the report differs", c.name)
		}
		if float64(failing) > 1.15*float64(conforming) {
			t.Errorf("%s: allocated %d bytes, against %d for a conforming document", c.name, failing, conforming)
		}
	}
}

// Count allocations, which don't depend on when GC runs. A generic tree
// costs over 300 bytes per single-field object before any typed decoding.
func TestDenseStory(t *testing.T) {
	const count = 100_000
	measure := func(op string, f func()) {
		t.Helper()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		f()
		runtime.ReadMemStats(&after)
		if used := after.TotalAlloc - before.TotalAlloc; used > 300*count {
			t.Errorf("%s allocated %d bytes for %d objects", op, used, count)
		}
	}
	list := func(item string, n int) string {
		return "[" + strings.TrimSuffix(strings.Repeat(item+",", n), ",") + "]"
	}
	const prefix = `{"troupe":"0.16","kind":"story","cover":"data:image/png;base64,AAAA",`
	ext := `{"org.example":` + list(`{"k":0}`, count) + "}"
	doc := prefix + `"ext":` + ext + "}"
	measure("ReadStory and MarshalJSON", func() {
		st, ds, err := troupe.ReadStory(strings.NewReader(doc))
		if err != nil || len(ds) != 0 || string(st.Ext) != ext {
			t.Fatal(err, ds)
		}
		if _, err := st.MarshalJSON(); err != nil {
			t.Fatal(err)
		}
	})

	// Fill the report before the examples. A draft still needs the typed
	// fields for editing, but never a second tree of the unchecked values.
	examples := list(list(`{"text":"x"}`, 1000), count/1000)
	draft := []byte(prefix + `"authors":` + list("0", 1000) + `,"about":false,"characters":[{"id":"c","name":"x","description":"x","examples":` + examples + `}]}`)
	measure("ReadStory and ReplaceFileFields on a draft", func() {
		st, ds, err := troupe.ReadStory(bytes.NewReader(draft))
		if err != nil || len(ds) != 1000 || !incomplete(ds) || st.Characters[0].Examples[99][999].Text != "x" {
			t.Fatal(err, len(ds))
		}
		out, err := troupe.ReplaceFileFields(draft, map[string]string{"/cover": "image.mp3"})
		if err != nil || !bytes.Contains(out, []byte(examples)) {
			t.Fatal(err)
		}
	})

	// Fill the byte budget with whitespace so a small case exercises
	// the bound on empty placeholders without allocating millions of them.
	bad := list("0", 1000)
	tail := `"characters":[{"id":"c","name":"x","description":"x","examples":[` + bad + "," + bad + `,[{"text":"kept"}]]}]}`
	r := io.MultiReader(strings.NewReader(prefix), io.LimitReader(spaces{}, 32<<20-int64(len(prefix)+len(tail))), strings.NewReader(tail))
	st, ds, err := troupe.ReadStory(r)
	if err != nil || !incomplete(ds) {
		t.Fatal(err, len(ds))
	}
	if got := st.Characters[0].Examples; len(got[1]) >= 1000 || got[2][0].Text != "kept" {
		t.Fatal("expected the malformed exchange alone to be shortened")
	}
}

// The conformance fixtures cannot exercise sizes beyond their own file limit.
func TestReadFileLimits(t *testing.T) {
	tests := []struct {
		name string
		read func() ([]troupe.Diagnostic, error)
	}{
		{"a story over 32 MiB", func() ([]troupe.Diagnostic, error) {
			_, d, err := troupe.ReadStory(io.MultiReader(strings.NewReader(`{"troupe":"0.16","kind":"story"}`), spaces{}))
			return d, err
		}},
		{"a session of another version over 256 MiB", func() ([]troupe.Diagnostic, error) {
			_, d, err := troupe.ReadSession(io.MultiReader(strings.NewReader(`{"troupe":"0.17","kind":"session"}`+"\n"), spaces{}))
			return d, err
		}},
		{"an archive over 544 MiB", func() ([]troupe.Diagnostic, error) {
			_, d, err := troupe.ReadPackage(failing{errors.New("read oversized archive")}, 544<<20+1)
			return d, err
		}},
		{"10,001 ZIP entries", pkg(func(w *zip.Writer) {
			for i := range 10_001 {
				if _, err := w.Create(fmt.Sprintf("f%d", i)); err != nil {
					panic(err)
				}
			}
		})},
		{"an unpacked size over 512 MiB", pkg(func(w *zip.Writer) {
			h := &zip.FileHeader{Name: "big", Method: zip.Store, UncompressedSize64: 512<<20 + 1}
			if _, err := w.CreateRaw(h); err != nil {
				panic(err)
			}
		})},
		{"a file of nonzero CRC marked with zero", pkg(func(w *zip.Writer) {
			data := `{"troupe":"0.16","kind":"session","id":"chat","scenario":"s"}`
			h := &zip.FileHeader{Name: "session.jsonl", Method: zip.Store, CRC32: 0, CompressedSize64: uint64(len(data)), UncompressedSize64: uint64(len(data))}
			f, err := w.CreateRaw(h)
			if err != nil {
				panic(err)
			}
			if _, err := f.Write([]byte(data)); err != nil {
				panic(err)
			}
		})},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			diags, err := tt.read()
			if err != nil {
				t.Fatal(err)
			}
			if len(diags) != 1 || diags[0].Code != troupe.CodeUnreadable {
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
	if _, _, err := troupe.ReadSession(io.MultiReader(strings.NewReader("{"), failing{fail})); !errors.Is(err, fail) {
		t.Errorf("ReadSession: %v", err)
	}
	if _, _, err := troupe.ReadPackage(failing{fail}, 100); !errors.Is(err, fail) {
		t.Errorf("ReadPackage: %v", err)
	}
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, data := range map[string]string{
		"story.json":    `{"troupe":"0.16","kind":"story"}`,
		"session.jsonl": `{"troupe":"0.16","kind":"session","id":"chat","scenario":"s"}`,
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
	if _, _, err := p.ReadSession(); !errors.Is(err, fail) {
		t.Errorf("Package.ReadSession: %v", err)
	}
	if _, err := p.Open("no-file"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing file: %v", err)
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
		if _, err := f.Write([]byte(`{"troupe":"0.16","kind":"story"}`)); err != nil {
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
		_, diags, err := troupe.ReadStory(strings.NewReader(`{"troupe":"0.16","kind":"story","cover":"` + c.uri + `"}`))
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
		st, _, err := troupe.ReadStory(strings.NewReader(`{"troupe":"0.16","kind":"story","name":"` + c.name + `"}`))
		if err != nil {
			t.Fatal(err)
		}
		if valid := st != nil; valid != c.valid {
			t.Errorf("%+q: valid %v, want %v", c.name, valid, c.valid)
		}
	}
}
