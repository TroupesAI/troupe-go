package troupe

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"encoding/json/jsontext"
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

type slot struct {
	pointer, value, media string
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
			if !yield(slot{pointer: fmt.Sprintf("/characters/%d/images/%d/src", i, j), value: image.Src, media: "image"}) {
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
			if !yield(slot{pointer: c + "/" + strconv.Itoa(k) + "/src", value: part.Src, media: part.Type}) {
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

// A required src goes with its whole list item. The list goes too if
// every item is removed (Format 2.2).
type rawSlot struct {
	pointer, list jsontext.Pointer
	src           raw
	media         string
	items         int
}

// slots visits the source bytes before any list is shortened. Paths beyond
// a limit still decide readability, and replacing one file must not require
// another copy of a draft's typed model (Format 12.2, 15.3).
func (doc raw) slots(line int) iter.Seq[rawSlot] {
	return func(yield func(rawSlot) bool) {
		if line > 1 {
			doc.sources("", "content", yield)
			return
		}
		if line == 0 {
			if !doc.source("", "cover", yield) {
				return
			}
			for i, sc := range doc.field("scenarios").items {
				for j, o := range sc.field("openings").items {
					if !o.sources(ptr("", "scenarios", i, "openings", j), "content", yield) {
						return
					}
				}
			}
		}
		for i, ch := range doc.field("characters").items {
			p := ptr("", "characters", i)
			if !ch.source(p, "avatar", yield) || !ch.sources(p, "images", yield) {
				return
			}
		}
		for i, w := range doc.field("worlds").items {
			for j, l := range w.field("locations").items {
				if !l.source(ptr("", "worlds", i, "locations", j), "image", yield) {
					return
				}
			}
		}
	}
}

func (obj raw) source(p jsontext.Pointer, key string, yield func(rawSlot) bool) bool {
	src := obj.field(key)
	return src.kind() != '"' || yield(rawSlot{pointer: p.AppendToken(key), src: src, media: "image"})
}

func (obj raw) sources(p jsontext.Pointer, key string, yield func(rawSlot) bool) bool {
	list := obj.field(key)
	var count int
	for i, item := range list.items {
		kind := "image"
		if key == "content" {
			kind, _ = item.field("type").scalar().(string)
			if kind != "image" && kind != "audio" && kind != "video" {
				continue
			}
		}
		src := item.field("src")
		if src.kind() != '"' {
			continue
		}
		if count == 0 {
			for range list.items {
				count++
			}
		}
		if !yield(rawSlot{pointer: ptr(p, key, i, "src"), src: src, media: kind, list: p.AppendToken(key), items: count}) {
			return false
		}
	}
	return true
}

func (doc raw) hasUpdates() bool {
	for _, val := range doc.field("set").members {
		if val.kind() != 'n' {
			return true
		}
	}
	for _, key := range []string{"entries", "drop"} {
		for range doc.field(key).items {
			return true
		}
	}
	return false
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
	if !jsontext.Value(doc).IsValid() {
		return nil, errors.New("troupe: the document isn't one JSON value")
	}
	out, err := replaceFileFields(doc, 0, values)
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
	if !jsontext.Value(doc).IsValid() {
		return nil, errors.New("the line isn't one JSON value")
	}
	out, err := replaceFileFields(doc, line, values)
	return append(out, end...), err
}

func replaceFileFields(doc raw, line int, values map[string]string) ([]byte, error) {
	rw := rewrite{doc: doc, within: map[jsontext.Pointer]bool{}, remove: map[jsontext.Pointer]bool{}}
	lost := map[jsontext.Pointer]int{}
	pending := maps.Clone(values)
	remaining := maxStorySize
	for f := range doc.slots(line) {
		p := string(f.pointer)
		v, ok := pending[p]
		if !ok || schemas().media[f.media].Validate(f.src.scalar()) != nil {
			continue
		}
		delete(pending, p)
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
			rw.spans = append(rw.spans, span{int64(doc.start(f.src)), int64(doc.end(f.src)), q})
			continue
		}
		if f.list == "" {
			rw.remove[f.pointer] = true
			continue
		}
		rw.remove[f.pointer.Parent()] = true
		if lost[f.list]++; lost[f.list] == f.items {
			if f.list == "/content" && !doc.hasUpdates() {
				return nil, errors.New("the message cannot be left without content")
			}
			rw.remove[f.list] = true
		}
	}
	if len(pending) > 0 {
		return nil, fmt.Errorf("%q names no field that holds a file", slices.Min(slices.Collect(maps.Keys(pending))))
	}
	if len(rw.remove) > 0 {
		for p := range rw.remove {
			rw.mark(p.Parent())
		}
		rw.dec = jsontext.NewDecoder(bytes.NewBuffer(doc), jsontext.AllowDuplicateNames(true))
		rw.value("")
	}
	slices.SortFunc(rw.spans, func(a, b span) int { return cmp.Compare(a.start, b.start) })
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
	doc    []byte
	dec    *jsontext.Decoder
	within map[jsontext.Pointer]bool // the values holding one to remove
	remove map[jsontext.Pointer]bool
	spans  []span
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
