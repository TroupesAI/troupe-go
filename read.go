package troupe

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/TroupesAI/troupe-go/internal/ijson"
)

// ReadStory reads and checks a story file (Format 15.3). It returns diagnostics
// sorted by location. The story is nil for unreadable input or a version
// failure. The error is r's, when reading it fails.
func ReadStory(r io.Reader) (*Story, []Diagnostic, error) {
	return readStoryAs(r, Version)
}

func readStoryAs(r io.Reader, version string) (*Story, []Diagnostic, error) {
	rd := reader{version: version}
	st, _, err := rd.story(r)
	return st, rd.diagnostics(), err
}

// ReadPackageStory reads story.json stored apart from a package, given
// the paths of its other files. Diagnostics name story.json.
func ReadPackageStory(r io.Reader, files []string) (*Story, []Diagnostic, error) {
	rd := packageReader(Version, "story.json", files)
	st, _, err := rd.story(r)
	return st, rd.diagnostics(), err
}

// ReadSession reads and checks a session file line by line (Format 11, 15.3).
// Any diagnostic makes the session nil. The error is r's, when reading it fails.
func ReadSession(r io.Reader) (*Session, []Diagnostic, error) {
	return readSessionAs(r, Version)
}

func readSessionAs(r io.Reader, version string) (*Session, []Diagnostic, error) {
	rd := reader{version: version}
	s, err := rd.session(r)
	return s, rd.diagnostics(), err
}

// ReadPackageSession reads session.jsonl stored apart from a package, given
// the paths of its other files. Diagnostics name session.jsonl and make
// the session nil.
func ReadPackageSession(r io.Reader, files []string) (*Session, []Diagnostic, error) {
	rd := packageReader(Version, "session.jsonl", files)
	s, err := rd.session(r)
	return s, rd.diagnostics(), err
}

func packageReader(version, file string, files []string) reader {
	rd := reader{version: version, file: file, files: map[string]bool{file: true}}
	for _, f := range files {
		rd.files[f] = true
	}
	return rd
}

// maxFailures is how many failures a report on a document holds. Past it, a
// session's later lines are checked only for readability (Format 15.3).
const maxFailures = 1000

type reader struct {
	checker
	version string
	file    string
	files   map[string]bool
	newer   bool
	full    bool // past maxFailures
	entries int
}

func (rd *reader) story(r io.Reader) (*Story, []byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxStorySize+1))
	if err != nil {
		return nil, nil, err
	}
	var st Story
	if !rd.document(data, 0, storyDoc, &st) {
		return nil, nil, nil
	}
	if rd.newer && len(rd.diags) > 0 {
		return nil, nil, nil
	}
	return &st, data, nil
}

// lines keeps line endings so byte limits count them only for the whole
// session (Format 11, 14).
func lines(r io.Reader) *bufio.Scanner {
	sc := bufio.NewScanner(r)
	sc.Buffer(nil, maxStorySize+3)
	searched := 0
	sc.Split(func(data []byte, atEOF bool) (int, []byte, error) {
		if i := bytes.IndexByte(data[searched:], '\n'); i >= 0 {
			i += searched
			searched = 0
			return i + 1, data[:i+1], nil
		}
		if atEOF && len(data) > 0 {
			searched = 0
			return len(data), data, nil
		}
		searched = len(data)
		return 0, nil, nil
	})
	return sc
}

func withoutEnding(line []byte) []byte {
	if len(line) > 0 && line[len(line)-1] == '\n' {
		return bytes.TrimSuffix(line[:len(line)-1], []byte("\r"))
	}
	return line
}

func (rd *reader) session(r io.Reader) (*Session, error) {
	input := &io.LimitedReader{R: r, N: maxSessionSize + 1}
	sc := lines(input)
	var s Session
	line := 0
	for sc.Scan() {
		line++
		if input.N == 0 || sc.Err() != nil {
			break
		}
		data := withoutEnding(sc.Bytes())
		if line == 1 {
			if !rd.document(data, line, headerDoc, &s.Header) {
				// The whole file counts even when the version rules out
				// judging its later lines (Format 15.3).
				if rd.diags[0].Code == CodeUnsupportedVersion {
					if _, err := io.Copy(io.Discard, input); err != nil {
						return nil, err
					}
					if input.N == 0 {
						rd.diags = []Diagnostic{{Code: CodeUnreadable}}
					}
				}
				return nil, nil
			}
			continue
		}
		var m Message
		if !rd.document(data, line, messageDoc, &m) {
			return nil, nil
		}
		// Keep checking later lines, but don't accumulate a Message
		// for every invalid line in a file of tiny JSON values.
		if len(rd.diags) == 0 {
			s.Messages = append(s.Messages, m)
		} else {
			s.Messages = nil
		}
	}
	if err := sc.Err(); err != nil && !errors.Is(err, bufio.ErrTooLong) {
		rd.diags = nil
		return nil, err
	}
	if line == 0 || input.N == 0 || errors.Is(sc.Err(), bufio.ErrTooLong) {
		rd.diags = []Diagnostic{{Code: CodeUnreadable, Line: line + 1}}
		return nil, nil
	}
	if !rd.full {
		rd.checkHead()
	}
	if len(rd.diags) > 0 {
		return nil, nil
	}
	return &s, nil
}

type docKind struct {
	kind   string
	schema func() *jsonschema.Schema
	scan   func(*scan, map[string]any)
}

var (
	storyDoc       = docKind{"story", func() *jsonschema.Schema { return schemas().story }, (*scan).story}
	headerDoc      = docKind{"session", func() *jsonschema.Schema { return schemas().header }, (*scan).header}
	messageDoc     = docKind{"", func() *jsonschema.Schema { return schemas().message }, (*scan).message}
	versionPattern = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
	messageID      = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// versions compares minor components without a machine-integer bound.
// Before 1.0 even a change of minor is incompatible (Format 13).
func versions(document, reader string) (newer, supported bool) {
	if document == reader {
		return false, true
	}
	major, minor, _ := strings.Cut(document, ".")
	want, now, _ := strings.Cut(reader, ".")
	if major != want || major == "0" {
		return false, false
	}
	return cmp.Or(cmp.Compare(len(minor), len(now)), strings.Compare(minor, now)) > 0, true
}

func writeVersion(document, writer string) string {
	writer = cmp.Or(writer, Version)
	if newer, ok := versions(document, writer); newer || !ok && document != "" {
		return document
	}
	return writer
}

// document checks one document or line and decodes it. A message
// that is I-JSON but not an object fails only the schema (Format 15.3).
func (rd *reader) document(data []byte, line int, k docKind, v any) bool {
	at := Diagnostic{Line: line}
	unreadable := false
	report := func(code Code, p jsontext.Pointer) {
		if rd.full && code != CodeUnreadable {
			return
		}
		d := at
		d.Code, d.Pointer = code, string(p)
		rd.diags = append(rd.diags, d)
		unreadable = unreadable || code == CodeUnreadable
	}
	if len(data) > maxStorySize {
		report(CodeUnreadable, "")
		return false
	}
	tree, err := ijson.Decode(data)
	if e, ok := errors.AsType[*ijson.Error](err); ok {
		report(CodeUnreadable, e.Pointer)
		return false
	}
	doc, _ := tree.(map[string]any)
	if k.kind != "" {
		if t, _ := doc["troupe"].(string); versionPattern.MatchString(t) {
			var supported bool
			if rd.newer, supported = versions(t, cmp.Or(rd.version, Version)); !supported {
				report(CodeUnsupportedVersion, "/troupe")
				return false
			}
		}
		if doc["kind"] != k.kind {
			report(CodeUnreadable, "")
			return false
		}
	} else if id, ok := doc["id"].(string); ok {
		at.Message = validID(id)
	}
	sc := scan{report: report, files: rd.files, entries: rd.entries}
	k.scan(&sc, doc)
	if line > 1 {
		rd.entries = sc.entries
	}
	if unreadable {
		return false
	}
	if rd.full {
		return true
	}
	validate(k.schema(), tree, rd.newer, report)
	if sc.trimmed {
		data, _ = json.Marshal(tree)
	}
	decode(data, v)
	switch v := v.(type) {
	case *Story:
		rd.checkStory(v)
	case *SessionHeader:
		rd.header(v)
	case *Message:
		rd.message(line, v)
	}
	// A mistake can fail several keywords at one place. Count it once.
	if len(rd.diags) > maxFailures {
		rd.diags = sortDiagnostics(rd.diags)
		rd.full = len(rd.diags) > maxFailures
	}
	return true
}

func (rd *reader) diagnostics() []Diagnostic {
	if rd.newer && len(rd.diags) > 0 {
		rd.diags = []Diagnostic{{Code: CodeUnsupportedOrInvalid, Line: min(rd.diags[0].Line, 1), Pointer: "/troupe"}}
	}
	for _, d := range rd.diags {
		if d.Code == CodeUnreadable {
			rd.diags = []Diagnostic{d}
			break
		}
	}
	for i := range rd.diags {
		rd.diags[i].File = rd.file
	}
	ds := sortDiagnostics(rd.diags)
	if len(ds) > maxFailures {
		ds = slices.Clone(ds[:maxFailures])
		ds[maxFailures-1].Incomplete = true
	}
	return ds
}
