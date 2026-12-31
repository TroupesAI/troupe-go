package troupe

import (
	"bytes"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"iter"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// FileField locates a package path or an embedded file (Format 12.2).
type FileField struct {
	Line      int    // the session line holding the field, from 1 for its header; 0 in a story
	Pointer   string // the field, as a JSON Pointer into its document
	Kind      string // "image", "audio" or "video", as declared by the field
	Path      string // a package path
	MediaType string // a data: URI's media type, such as "image/png"
	Data      []byte // a data: URI's content, decoded
}

// FileFields yields the story's cover, portraits, location images and
// opening media in order. It skips invalid sources and decodes data URIs
// one at a time.
func (st *Story) FileFields() iter.Seq[FileField] {
	return func(yield func(FileField) bool) {
		fileFields(0, storySlots(st), yield)
	}
}

// FileFields yields header portraits and location images, then message
// media, as Story.FileFields does.
func (s *Session) FileFields() iter.Seq[FileField] {
	return func(yield func(FileField) bool) {
		if !fileFields(1, headerSlots(&s.Header), yield) {
			return
		}
		for i := range s.Messages {
			if !fileFields(i+2, contentSlots("", s.Messages[i].Content), yield) {
				return
			}
		}
	}
}

// fileFields yields the fields of a document's slots that hold a file,
// reporting false when yield stops.
func fileFields(line int, slots iter.Seq[slot], yield func(FileField) bool) bool {
	for s := range slots {
		if f, ok := fileValue(s); ok {
			f.Line, f.Pointer, f.Kind = line, s.pointer, s.media
			if !yield(f) {
				return false
			}
		}
	}
	return true
}

// A required src goes with its whole list item. The list goes too if
// every item is removed (Format 2.2).
type slot struct {
	pointer, value string
	media          string
	list           string
	items          int
}

func storySlots(st *Story) iter.Seq[slot] {
	return func(yield func(slot) bool) {
		if !yield(slot{pointer: "/cover", value: st.Cover, media: "image"}) || !ownerSlots(st.Characters, st.Worlds, yield) {
			return
		}
		for i, s := range st.Scenarios {
			for j, o := range s.Openings {
				for f := range contentSlots(fmt.Sprintf("/scenarios/%d/openings/%d", i, j), o.Content) {
					if !yield(f) {
						return
					}
				}
			}
		}
	}
}

func headerSlots(h *SessionHeader) iter.Seq[slot] {
	return func(yield func(slot) bool) {
		ownerSlots(h.Characters, h.Worlds, yield)
	}
}

// ownerSlots yields avatars, alternate portraits and location images,
// reporting false when yield stops.
func ownerSlots(characters []Character, worlds []World, yield func(slot) bool) bool {
	for i, c := range characters {
		if !yield(slot{pointer: fmt.Sprintf("/characters/%d/avatar", i), value: c.Avatar, media: "image"}) {
			return false
		}
		for j, image := range c.Images {
			list := fmt.Sprintf("/characters/%d/images", i)
			if !yield(slot{pointer: fmt.Sprintf("%s/%d/src", list, j), value: image.Src, media: "image", list: list, items: len(c.Images)}) {
				return false
			}
		}
	}
	for i, w := range worlds {
		for j, l := range w.Locations {
			if !yield(slot{pointer: fmt.Sprintf("/worlds/%d/locations/%d/image", i, j), value: l.Image, media: "image"}) {
				return false
			}
		}
	}
	return true
}

func contentSlots(p string, content []Part) iter.Seq[slot] {
	return func(yield func(slot) bool) {
		c := p + "/content"
		for k, part := range content {
			if part.Type != "image" && part.Type != "video" && part.Type != "audio" {
				continue
			}
			if !yield(slot{pointer: c + "/" + strconv.Itoa(k) + "/src", value: part.Src, media: part.Type, list: c, items: len(content)}) {
				return
			}
		}
	}
}

func fileValue(s slot) (FileField, bool) {
	if s.value == "" || schemas().media[s.media].Validate(s.value) != nil {
		return FileField{}, false
	}
	if isPackageFile(s.value) {
		return FileField{Path: s.value}, true
	}
	media, payload, _ := strings.Cut(s.value[len("data:"):], ";base64,")
	data, _ := base64.StdEncoding.DecodeString(payload)
	return FileField{MediaType: media, Data: data}, true
}

// ReplaceFileFields replaces media sources in a story's JSON at the
// pointers Story.FileFields gives. An empty value removes the field, or
// the whole portrait or media part when it requires the field. An empty
// images or content list is omitted (Format 2.2). All other bytes apart
// from separators are preserved, including opaque data (Format 13).
func ReplaceFileFields(doc []byte, values map[string]string) ([]byte, error) {
	if len(doc) > maxStorySize {
		return nil, errSize
	}
	var st Story
	if json.Unmarshal(doc, &st, lenient) != nil {
		return nil, errors.New("troupe: the document isn't one JSON value")
	}
	out, err := replaceFileFields(doc, storySlots(&st), values, true)
	if err != nil {
		return nil, fmt.Errorf("troupe: %w", err)
	}
	return out, nil
}

// ReplaceSessionFileFields replaces a session's media as ReplaceFileFields
// does, by line and pointer. A message cannot lose its last part unless it
// has a set, entries or drop (Format 11.1). Lines stream with their original
// endings. Discard the output on error.
func ReplaceSessionFileFields(w io.Writer, r io.Reader, values map[int]map[string]string) error {
	input := &io.LimitedReader{R: r, N: maxSessionSize + 1}
	sc := lines(input)
	size, line := 0, 0
	for sc.Scan() {
		if err := sc.Err(); err != nil {
			return err
		}
		line++
		data := sc.Bytes()
		if input.N == 0 || len(withoutEnding(data)) > maxStorySize {
			return errSize
		}
		if v, ok := values[line]; ok {
			var err error
			if data, err = replaceLine(line, data, v); err != nil {
				return fmt.Errorf("troupe: line %d: %w", line, err)
			}
		}
		if size += len(data); size > maxSessionSize {
			return errSize
		}
		if _, err := w.Write(data); err != nil {
			return err
		}
	}
	if sc.Err() != nil {
		return sc.Err()
	}
	for _, l := range slices.Sorted(maps.Keys(values)) {
		if l < 1 || l > line {
			return fmt.Errorf("troupe: the session has no line %d", l)
		}
	}
	return nil
}

var errSize = errors.New("troupe: over the size limit")

// replaceLine replaces the file fields of a session's line, data, keeping
// its ending (Format 11).
func replaceLine(line int, data []byte, values map[string]string) ([]byte, error) {
	doc := withoutEnding(data)
	end := data[len(doc):]
	var out []byte
	var err error
	if line == 1 {
		var h SessionHeader
		if json.Unmarshal(doc, &h, lenient) != nil {
			return nil, errNotLine
		}
		out, err = replaceFileFields(doc, headerSlots(&h), values, true)
	} else {
		var m Message
		if json.Unmarshal(doc, &m, lenient) != nil {
			return nil, errNotLine
		}
		out, err = replaceFileFields(doc, contentSlots("", m.Content), values, len(m.Set)+len(m.Entries)+len(m.Drop) > 0)
	}
	return append(out, end...), err
}

var errNotLine = errors.New("the line isn't one JSON value")

func replaceFileFields(doc []byte, slots iter.Seq[slot], values map[string]string, allowEmpty bool) ([]byte, error) {
	fields := map[string]slot{}
	for s := range slots {
		if _, named := values[s.pointer]; named && schemas().media[s.media].Validate(s.value) == nil {
			fields[s.pointer] = s
		}
	}
	rw := rewrite{doc: doc, within: map[jsontext.Pointer]bool{}, replace: map[jsontext.Pointer][]byte{}, remove: map[jsontext.Pointer]bool{}}
	lost := map[string]int{}
	remaining := maxStorySize
	for _, p := range slices.Sorted(maps.Keys(values)) {
		f, ok := fields[p]
		if !ok {
			return nil, fmt.Errorf("%q names no field that holds a file", p)
		}
		v := values[p]
		if v != "" {
			// The same large URI can replace many fields. Bound the
			// copies before quoting any that cannot fit (Format 14).
			if len(v) > remaining-2 {
				return nil, errSize
			}
			if schemas().media[f.media].Validate(v) != nil {
				return nil, fmt.Errorf("the value for %q holds no file", p)
			}
			q, _ := jsontext.AppendQuote(nil, v)
			remaining -= len(q)
			rw.replace[jsontext.Pointer(p)] = q
			continue
		}
		if f.list == "" {
			rw.remove[jsontext.Pointer(p)] = true
			continue
		}
		rw.remove[jsontext.Pointer(p).Parent()] = true
		if lost[f.list]++; lost[f.list] == f.items {
			if f.list == "/content" && !allowEmpty {
				return nil, errors.New("the message cannot be left without content")
			}
			rw.remove[jsontext.Pointer(f.list)] = true
		}
	}
	for p := range rw.replace {
		rw.mark(p)
	}
	for p := range rw.remove {
		rw.mark(p.Parent())
	}
	rw.dec = jsontext.NewDecoder(bytes.NewReader(doc))
	// doc decoded, so reading it can't fail.
	rw.value("")
	size := int64(len(doc))
	for _, s := range rw.spans {
		size += int64(len(s.value)) - (s.end - s.start)
	}
	if size > maxStorySize {
		return nil, errSize
	}
	out := make([]byte, 0, size)
	last := int64(0)
	for _, s := range rw.spans {
		out = append(append(out, doc[last:s.start]...), s.value...)
		last = s.end
	}
	return append(out, doc[last:]...), nil
}

// rewrite finds the spans of a document to replace and remove.
type rewrite struct {
	doc     []byte
	dec     *jsontext.Decoder
	within  map[jsontext.Pointer]bool // the values holding one to change, and those changed
	replace map[jsontext.Pointer][]byte
	remove  map[jsontext.Pointer]bool
	spans   []span // in document order
}

// span is the bytes of a document from start to end, which value replaces.
type span struct {
	start, end int64
	value      []byte
}

// mark marks p and the values holding it as within.
func (rw *rewrite) mark(p jsontext.Pointer) {
	for ; !rw.within[p]; p = p.Parent() {
		rw.within[p] = true
		if p == "" {
			return
		}
	}
}

// value reads the value at p, descending only into what holds one to change.
func (rw *rewrite) value(p jsontext.Pointer) {
	if !rw.within[p] {
		_ = rw.dec.SkipValue()
		return
	}
	kind := rw.dec.PeekKind()
	if kind == '"' {
		v, _ := rw.dec.ReadValue()
		if q, ok := rw.replace[p]; ok {
			end := rw.dec.InputOffset()
			rw.spans = append(rw.spans, span{end - int64(len(v)), end, q})
		}
		return
	}
	if kind != '{' && kind != '[' {
		_ = rw.dec.SkipValue()
		return
	}
	_, _ = rw.dec.ReadToken()
	kept := false // whether a member or item before this one is kept
	for i := 0; rw.dec.PeekKind() != '}' && rw.dec.PeekKind() != ']'; i++ {
		before := rw.dec.InputOffset()
		child := p.AppendToken(strconv.Itoa(i))
		if kind == '{' {
			name, _ := rw.dec.ReadToken()
			child = p.AppendToken(name.String())
		}
		if !rw.remove[child] {
			kept = true
			rw.value(child)
			continue
		}
		_ = rw.dec.SkipValue()
		// Removed with the comma before it, or, when nothing before it is
		// kept, the comma after it, so what is left stays JSON.
		start, end := separated(rw.doc, before), rw.dec.InputOffset()
		if kept {
			start = before
		} else if rw.doc[skipSpace(rw.doc, end)] == ',' {
			end = separated(rw.doc, end)
		}
		rw.spans = append(rw.spans, span{start, end, nil})
	}
	_, _ = rw.dec.ReadToken()
}

// separated returns the offset of the first byte from off that is neither
// JSON whitespace nor the comma that may separate two values.
func separated(doc []byte, off int64) int64 {
	off = skipSpace(doc, off)
	if doc[off] == ',' {
		off = skipSpace(doc, off+1)
	}
	return off
}

// skipSpace returns the offset of the first byte from off that isn't JSON
// whitespace.
func skipSpace(doc []byte, off int64) int64 {
	for strings.IndexByte(" \t\r\n", doc[off]) >= 0 {
		off++
	}
	return off
}
