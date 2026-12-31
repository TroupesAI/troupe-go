package troupe_test

import (
	"archive/zip"
	"bytes"
	"cmp"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/TroupesAI/troupe-go"
)

// spec holds the copy of the spec repository's files: the cases are in
// conformance/cases, and the files they name are relative to theirs.
var spec = os.DirFS("spec")

type testCase struct {
	Story     jsontext.Value `json:"story"`
	StoryFile string         `json:"storyFile"`
	Session   *struct {
		Header   jsontext.Value   `json:"header"`
		Messages []jsontext.Value `json:"messages"`
	} `json:"session"`
	SessionFile string `json:"sessionFile"`
	Tests       []test `json:"tests"`

	path string // relative to conformance/cases
}

type test struct {
	Type   string         `json:"type"`
	Name   string         `json:"name"`
	Expect jsontext.Value `json:"expect"`

	At        string                    `json:"at"`
	Absent    []string                  `json:"absent"`
	Expr      string                    `json:"expr"`
	Self      string                    `json:"self"`
	Text      string                    `json:"text"`
	Char      string                    `json:"char"`
	Owner     string                    `json:"owner"`
	Notes     string                    `json:"notes"`
	For       string                    `json:"for"`
	Retrieved []string                  `json:"retrieved"`
	Draws     jsontext.Value            `json:"draws"`
	Opening   string                    `json:"opening"`
	Players   []string                  `json:"players"`
	Set       map[string]jsontext.Value `json:"set"`
	Changes   map[string]jsontext.Value `json:"changes"`
	Character string                    `json:"character"`
	Field     string                    `json:"field"`
	Reader    string                    `json:"reader"`

	// knows, and macro, whose part is an object of message and index
	Message string         `json:"message"`
	Part    jsontext.Value `json:"part"`

	// parse, and text as for macro
	Kind   string `json:"kind"`
	Base64 string `json:"base64"`
}

// TestConformance runs the spec's conformance suite (spec/conformance).
func TestConformance(t *testing.T) {
	cases, err := fs.Sub(spec, "conformance/cases")
	if err != nil {
		t.Fatal(err)
	}
	paths, err := fs.Glob(cases, "*/*.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatal("no cases in spec/conformance/cases")
	}
	for _, name := range paths {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			data, err := fs.ReadFile(cases, name)
			if err != nil {
				t.Fatal(err)
			}
			c := testCase{path: name}
			if err := json.Unmarshal(data, &c); err != nil {
				t.Fatal(err)
			}
			var draws fixtureDraws
			for i, tc := range c.Tests {
				test := strconv.Itoa(i)
				if tc.Name != "" {
					test += " " + tc.Name
				}
				t.Run(test, func(t *testing.T) {
					run(t, &c, tc, &draws)
				})
			}
		})
	}
}

// The protocol supplies just the new draws in each test (section 2).
// Only troupe decides which requests share a result.
type fixtureDraws struct {
	chance  func(string) float64
	random  func(int) int
	chances map[[32]byte]float64
	options map[[32]byte]int
}

func (d *fixtureDraws) Chance(ref string, key [32]byte) float64 {
	if d.chances == nil {
		d.chances = map[[32]byte]float64{}
	}
	if _, ok := d.chances[key]; !ok {
		d.chances[key] = d.chance(ref)
	}
	return d.chances[key]
}

func (d *fixtureDraws) Random(key [32]byte, n int) int {
	if d.options == nil {
		d.options = map[[32]byte]int{}
	}
	if _, ok := d.options[key]; !ok {
		d.options[key] = d.random(n)
	}
	return d.options[key]
}

type checkExpect struct {
	Codes    []string `json:"codes"`
	Includes []struct {
		Code string `json:"code"`
		At   string `json:"at"`
	} `json:"includes"`
	Package   string              `json:"package"`
	Documents map[string][]string `json:"documents"`
	Rewrite   bool                `json:"rewrite"`
	Failures  int                 `json:"failures"`
}

func decodeFixture(t *testing.T, raw jsontext.Value, v any) {
	t.Helper()
	if err := json.Unmarshal(raw, v, json.RejectUnknownMembers(true)); err != nil {
		t.Fatal(err)
	}
}

func run(t *testing.T, c *testCase, tc test, draws *fixtureDraws) {
	t.Helper()
	if tc.Type == "parse" {
		runParse(t, tc)
		return
	}
	st, s, diags, err := c.read()
	if err != nil {
		t.Fatal(err)
	}
	if tc.Type == "check" {
		var want checkExpect
		decodeFixture(t, tc.Expect, &want)
		compareDiagnostics(t, diags, want)
		return
	}
	if len(diags) > 0 {
		t.Fatalf("nonconforming fixture: %v", diags)
	}
	play, err := troupe.NewPlay(st, s)
	if err != nil {
		t.Fatal(err)
	}
	if s == nil {
		s = &troupe.Session{Header: troupe.SessionHeader{Scenario: st.Scenarios[0].ID}}
	}
	at := cmp.Or(tc.At, s.Head())
	state := play.Initial()
	if at != "" {
		state, err = play.StateAt(at)
		if err != nil {
			t.Fatal(err)
		}
	}
	var indices []int
	var chances map[string]float64
	switch tc.Draws.Kind() {
	case '[':
		decodeFixture(t, tc.Draws, &indices)
	case '{':
		decodeFixture(t, tc.Draws, &chances)
	}
	draws.random = func(n int) int {
		if len(indices) == 0 || indices[0] < 0 || indices[0] >= n {
			t.Fatalf("unexpected draw among %d options, remaining %v", n, indices)
		}
		index := indices[0]
		indices = indices[1:]
		return index
	}
	draws.chance = func(ref string) float64 {
		v, ok := chances[ref]
		if !ok {
			t.Fatalf("unexpected chance draw for %s", ref)
		}
		delete(chances, ref)
		return v
	}
	t.Cleanup(func() {
		if len(indices)+len(chances) > 0 {
			t.Errorf("unused draws: %v %v", indices, chances)
		}
	})
	message := func(id string) *troupe.Message {
		for i := range s.Messages {
			if s.Messages[i].ID == id {
				return &s.Messages[i]
			}
		}
		t.Fatalf("unknown message %s", id)
		return nil
	}
	owner := func(id string) string {
		switch id {
		case "", s.Header.Scenario:
			return "scenarios/" + s.Header.Scenario
		case "session":
			return id
		}
		for _, chars := range [][]troupe.Character{st.Characters, s.Header.Characters} {
			for _, ch := range chars {
				if ch.ID == id {
					return "characters/" + id
				}
			}
		}
		return "worlds/" + id
	}
	var got any
	switch tc.Type {
	case "state":
		var want map[string]jsontext.Value
		decodeFixture(t, tc.Expect, &want)
		flat := values(state)
		for key, val := range want {
			x, ok := flat[key]
			if same, err := sameJSON(x, val); !ok || err != nil || !same {
				t.Errorf("%s is %v, want %s (%v)", key, x, val, err)
			}
		}
		for _, key := range tc.Absent {
			if _, ok := flat[key]; ok {
				t.Errorf("%s is in the state", key)
			}
		}
		return
	case "knows":
		if tc.Character != "" {
			got = state.CharacterKnownBy(tc.Character, tc.Field)
			break
		}
		m := message(tc.Message)
		before := play.Initial()
		if m.Parent != "" {
			before, err = play.StateAt(m.Parent)
			if err != nil {
				t.Fatal(err)
			}
		}
		var part int
		decodeFixture(t, tc.Part, &part)
		got = play.KnownBy(before, m)[part]
	case "macro":
		if tc.Part != nil {
			var part struct {
				Message string `json:"message"`
				Index   int    `json:"index"`
			}
			decodeFixture(t, tc.Part, &part)
			got = message(part.Message).Content[part.Index].Text
			break
		}
		if tc.Notes != "" {
			got = state.Render(tc.Text, owner(""), tc.Notes)
			break
		}
		// Repeated text with the same owner represents the same entry
		// (conformance README section 3.2).
		entry := troupe.ActiveEntry{Owner: owner(tc.Owner), Entry: troupe.Entry{ID: tc.Text, Text: tc.Text}}
		got = play.PointAt(state, nil, tc.For).RenderEntry(entry, draws)
	case "condition", "active":
		recent, err := pathTo(s, at)
		if err != nil {
			t.Fatal(err)
		}
		point := play.PointAt(play.Initial(), recent, cmp.Or(tc.Char, tc.For, "narrator"))
		if tc.Type == "condition" {
			result, err := point.Eval(tc.Expr, owner(tc.Self))
			if err != nil {
				got = map[string]bool{"checkError": true}
			} else {
				got = result
			}
		} else {
			var refs, session []string
			for _, e := range point.Active(tc.Retrieved, draws) {
				if strings.HasPrefix(e.Ref(), "session/") {
					session = append(session, e.Ref())
				} else {
					refs = append(refs, e.Ref())
				}
			}
			slices.Sort(refs)
			got = append(refs, session...)
		}
	case "root":
		root, err := play.Root(tc.Opening, tc.Players, tc.Set, tc.Changes, draws.random)
		if err != nil {
			if !reflect.DeepEqual(root, troupe.Message{}) {
				t.Fatal("failed root returned a partial message")
			}
			got = map[string]bool{"writeError": true}
		} else {
			got = struct {
				Set     map[string]jsontext.Value `json:"set"`
				Content []troupe.Part             `json:"content,omitempty"`
			}{root.Set, root.Content}
		}
	default:
		t.Fatalf("unknown test type %s", tc.Type)
	}
	if same, err := sameJSON(got, tc.Expect); err != nil || !same {
		data, _ := json.Marshal(got)
		t.Errorf("got %s, want %s (%v)", data, tc.Expect, err)
	}
}

func compareDiagnostics(t *testing.T, diags []troupe.Diagnostic, want checkExpect) {
	t.Helper()
	// Check exclusive failures before taking the union. Archive errors
	// can name several files, and each document has its own report.
	documents := map[string][]troupe.Diagnostic{}
	for _, d := range diags {
		name := d.File
		if name == "" {
			name = "story.json"
			if d.Line > 0 {
				name = "session.jsonl"
			}
		}
		documents[name] = append(documents[name], d)
	}
	primary := map[string]int{}
	for _, w := range want.Includes {
		name := "story.json"
		if strings.HasPrefix(w.At, "header") || strings.HasPrefix(w.At, "message:") {
			name = "session.jsonl"
		}
		primary[name]++
		ds := documents[name]
		if !incomplete(ds) && !slices.ContainsFunc(ds, func(d troupe.Diagnostic) bool { return string(d.Code) == w.Code && d.Location() == w.At }) {
			t.Errorf("no %s at %s in %v", w.Code, w.At, diags)
		}
	}
	most := 0
	for name, ds := range documents {
		for _, d := range ds {
			if exclusive(d.Code) && (len(ds) != 1 || d.Incomplete) {
				t.Errorf("%s: %s must be the entire report", name, d.Code)
				break
			}
		}
		n := distinct(ds)
		most = max(most, n)
		// Only the fixture can establish independence (sections 3.4, 3.6).
		if incomplete(ds) && (max(want.Failures, primary[name]) < 1000 || n < 1000) {
			t.Errorf("%s: incomplete report without 1,000 independent failures", name)
		}
	}
	if !incomplete(diags) && most < want.Failures {
		t.Errorf("%d failures, want %d", most, want.Failures)
	}
	for name, codes := range want.Documents {
		if err := compareCodes(documents[name], codes); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := compareCodes(diags, want.Codes); err != nil {
		t.Error(err)
	}
}

func runParse(t *testing.T, tc test) {
	t.Helper()
	var want checkExpect
	decodeFixture(t, tc.Expect, &want)
	input := []byte(tc.Text)
	var err error
	if tc.Base64 != "" {
		input, err = base64.StdEncoding.DecodeString(tc.Base64)
		if err != nil {
			t.Fatal(err)
		}
	}
	version := cmp.Or(tc.Reader, troupe.Version)
	var st *troupe.Story
	var s *troupe.Session
	var pkg *troupe.Package
	var ds []troupe.Diagnostic
	r := bytes.NewReader(input)
	switch tc.Kind {
	case "story":
		st, ds, err = troupe.ReadStoryAs(r, version)
	case "session":
		s, ds, err = troupe.ReadSessionAs(r, version)
	case "package":
		pkg, ds, err = troupe.ReadPackageAs(r, r.Size(), version)
		if want.Package != "" && (pkg == nil || pkg.SessionPackage != (want.Package == "session")) {
			t.Fatalf("want %s package, diagnostics %v", want.Package, ds)
		}
		if pkg != nil {
			st = pkg.Story
		}
		if err == nil && pkg != nil && pkg.SessionPackage {
			var sds []troupe.Diagnostic
			s, sds, err = pkg.ReadSession()
			ds = append(ds, sds...)
		}
	default:
		t.Fatalf("unknown kind %s", tc.Kind)
	}
	if err != nil {
		t.Fatal(err)
	}
	compareDiagnostics(t, ds, want)
	if !want.Rewrite || t.Failed() {
		return
	}

	// Compare the entire rewritten artifact with the original, independently
	// of the fields understood by the typed model (protocol 3.6).
	var data bytes.Buffer
	var archive *troupe.PackageWriter
	var files []string
	if pkg != nil {
		archive = troupe.NewPackageWriter(&data)
		files = append([]string{}, pkg.Files...)
		if st != nil {
			files = append(files, "story.json")
		}
	}
	create := func(name string) io.Writer {
		if archive == nil {
			return &data
		}
		w, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	if st != nil {
		st.Name = "Edited"
		b, err := troupe.WriteStoryAs(st, version)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = create("story.json").Write(b); err != nil {
			t.Fatal(err)
		}
	}
	if s != nil {
		s.Header.Name = "Edited"
		if err := troupe.WriteSessionAs(create("session.jsonl"), s, files, version); err != nil {
			t.Fatal(err)
		}
	}
	if archive == nil {
		saved := compareDocument(t, tc.Kind, input, data.Bytes(), version)
		if tc.Kind == "story" {
			_, ds, err = troupe.ReadStoryAs(&data, saved)
		} else {
			_, ds, err = troupe.ReadSessionAs(&data, saved)
		}
		// Only the newer fixtures define annotation, on the root and
		// nested objects. Its value was checked in the complete JSON.
		if saved != version {
			ds = slices.DeleteFunc(ds, func(d troupe.Diagnostic) bool {
				return d.Code == troupe.CodeSchema && strings.HasSuffix(d.Pointer, "/annotation")
			})
		}
		if err != nil || len(ds) > 0 {
			t.Fatal(err, ds)
		}
		return
	}
	for _, name := range pkg.Files {
		f, err := pkg.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.Copy(create(name), f); err != nil {
			t.Fatal(err)
		}
		if err = f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	saved, ds, err := troupe.ReadPackageAs(bytes.NewReader(data.Bytes()), int64(data.Len()), version)
	if err != nil || len(ds) > 0 {
		t.Fatal(err, ds)
	}
	if s != nil {
		if _, ds, err = saved.ReadSession(); err != nil || len(ds) > 0 {
			t.Fatal(err, ds)
		}
	}
	before, after := unpack(t, input), unpack(t, data.Bytes())
	if !slices.Equal(slices.Sorted(maps.Keys(before)), slices.Sorted(maps.Keys(after))) {
		t.Fatal("package members changed")
	}
	for name, original := range before {
		switch name {
		case "story.json":
			compareDocument(t, "story", original, after[name], version)
		case "session.jsonl":
			compareDocument(t, "session", original, after[name], version)
		default:
			if !bytes.Equal(original, after[name]) {
				t.Errorf("%s changed", name)
			}
		}
	}
}

func unpack(t *testing.T, data []byte) map[string][]byte {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]byte{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		out[f.Name], err = io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		if err = r.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func compareDocument(t *testing.T, kind string, before, after []byte, version string) string {
	t.Helper()
	lines := func(b []byte) [][]byte {
		if kind == "story" {
			return [][]byte{b}
		}
		return bytes.Split(bytes.TrimSuffix(b, []byte("\n")), []byte("\n"))
	}
	orig, saved := lines(before), lines(after)
	if len(orig) != len(saved) {
		t.Fatal("line count changed")
	}
	var savedVersion string
	for i, line := range orig {
		var want, got map[string]any
		decodeFixture(t, line, &want)
		decodeFixture(t, saved[i], &got)
		if i == 0 {
			minor := func(v string) int {
				_, m, _ := strings.Cut(v, ".")
				n, err := strconv.Atoi(m)
				if err != nil {
					t.Fatal(err)
				}
				return n
			}
			if minor(version) > minor(want["troupe"].(string)) {
				want["troupe"] = version
			}
			savedVersion = want["troupe"].(string)
			want["name"] = "Edited"
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s line %d: got %s, want %v", kind, i+1, saved[i], want)
		}
	}
	return savedVersion
}

// pathTo returns the messages of s on the path from a root to id.
func pathTo(s *troupe.Session, id string) ([]troupe.Message, error) {
	var path []troupe.Message
	for id != "" {
		i := slices.IndexFunc(s.Messages, func(m troupe.Message) bool { return m.ID == id })
		if i < 0 {
			return nil, fmt.Errorf("no message %s", id)
		}
		path = append(path, s.Messages[i])
		id = s.Messages[i].Parent
	}
	slices.Reverse(path)
	return path, nil
}

// sameJSON reports whether got, encoded as JSON, equals want, comparing
// numbers as doubles (conformance README section 3).
func sameJSON(got any, want jsontext.Value) (bool, error) {
	data, err := json.Marshal(got)
	if err != nil {
		return false, err
	}
	var g, w any
	if err := json.Unmarshal(data, &g); err != nil {
		return false, err
	}
	if err := json.Unmarshal(want, &w); err != nil {
		return false, err
	}
	return reflect.DeepEqual(g, w), nil
}

// read reads a fresh copy of the case's story and session, as conformance
// README section 1 describes them, with the diagnostics of reading them.
func (c *testCase) read() (*troupe.Story, *troupe.Session, []troupe.Diagnostic, error) {
	if path.Base(c.StoryFile) == "story.json" {
		st, s, diags, err := c.readPackage()
		if err != nil || s != nil || c.Session == nil {
			return st, s, diags, err
		}
		s, sdiags, err := c.readSession()
		return st, s, append(diags, sdiags...), err
	}
	var story []byte
	var err error
	switch {
	case c.StoryFile != "":
		story, err = fs.ReadFile(spec, c.file(c.StoryFile))
	case c.Story != nil:
		story, err = withVersion(c.Story)
	default:
		story, err = withVersion(jsontext.Value(`{"kind":"story"}`))
	}
	if err != nil {
		return nil, nil, nil, err
	}
	st, diags, err := troupe.ReadStory(bytes.NewReader(story))
	if err != nil {
		return nil, nil, nil, err
	}
	if st == nil {
		return nil, nil, nil, fmt.Errorf("the story doesn't read: %v", diags)
	}
	if c.SessionFile == "" && c.Session == nil {
		return st, nil, diags, nil
	}
	s, sdiags, err := c.readSession()
	return st, s, append(diags, sdiags...), err
}

// readSession reads the case's session, from its file or as given inline.
func (c *testCase) readSession() (*troupe.Session, []troupe.Diagnostic, error) {
	var session []byte
	var err error
	switch {
	case c.SessionFile != "":
		session, err = fs.ReadFile(spec, c.file(c.SessionFile))
	default:
		var header []byte
		if header, err = withVersion(c.Session.Header); err != nil {
			return nil, nil, err
		}
		lines := [][]byte{header}
		for _, m := range c.Session.Messages {
			line := slices.Clone(m)
			if err := line.Compact(); err != nil {
				return nil, nil, err
			}
			lines = append(lines, line)
		}
		session = bytes.Join(lines, []byte("\n"))
	}
	if err != nil {
		return nil, nil, err
	}
	return troupe.ReadSession(bytes.NewReader(session))
}

// readPackage reads the package whose story.json the case names, zipped from
// its directory, and the session of it the case names: a story.json is a
// package's, and a session beside it one of its sessions (conformance README
// section 1).
func (c *testCase) readPackage() (*troupe.Story, *troupe.Session, []troupe.Diagnostic, error) {
	dir := path.Dir(c.file(c.StoryFile))
	files, err := fs.Sub(spec, dir)
	if err != nil {
		return nil, nil, nil, err
	}
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	if err := w.AddFS(files); err != nil {
		return nil, nil, nil, err
	}
	if err := w.Close(); err != nil {
		return nil, nil, nil, err
	}
	p, diags, err := troupe.ReadPackage(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		return nil, nil, nil, err
	}
	if p == nil {
		return nil, nil, nil, fmt.Errorf("the package doesn't read: %v", diags)
	}
	if c.SessionFile != "" {
		s, sdiags, err := p.ReadSession()
		return p.Story, s, append(diags, sdiags...), err
	}
	return p.Story, nil, diags, nil
}

// file returns the path within spec of a file the case names.
func (c *testCase) file(name string) string {
	return path.Join("conformance/cases", path.Dir(c.path), name)
}

// withVersion returns the document doc with troupe set to the spec version,
// as the runner sets it before anything else (conformance README section 1).
func withVersion(doc jsontext.Value) ([]byte, error) {
	var members map[string]jsontext.Value
	if err := json.Unmarshal(doc, &members); err != nil {
		return nil, err
	}
	members["troupe"] = jsontext.Value(strconv.Quote(troupe.Version))
	return json.Marshal(members)
}

func incomplete(diags []troupe.Diagnostic) bool {
	return slices.ContainsFunc(diags, func(d troupe.Diagnostic) bool { return d.Incomplete })
}

// distinct counts pairs of a code and a location (section 3.6).
func distinct(diags []troupe.Diagnostic) int {
	seen := map[troupe.Diagnostic]bool{}
	for _, d := range diags {
		d.Incomplete = false
		seen[d] = true
	}
	return len(seen)
}

func exclusive(code troupe.Code) bool {
	return code == troupe.CodeUnreadable || code == troupe.CodeUnsupportedVersion || code == troupe.CodeUnsupportedOrInvalid
}

// Section 3.4 permits secondary diagnostics, and an incomplete report to lack
// codes, except for unreadable input and version failures, for which Format
// 15.3 requires a single code.
func compareCodes(diags []troupe.Diagnostic, want []string) error {
	got := map[string]bool{}
	for _, d := range diags {
		got[string(d.Code)] = true
	}
	if len(want) == 0 && len(got) > 0 {
		return fmt.Errorf("want no diagnostics, got %v", diags)
	}
	for _, code := range want {
		if !got[code] && (exclusive(troupe.Code(code)) || !incomplete(diags)) {
			return fmt.Errorf("want %v, got %v", want, diags)
		}
	}
	return nil
}
