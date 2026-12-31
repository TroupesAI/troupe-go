package troupe

import (
	"bytes"
	"encoding/json/jsontext"
	"strconv"
	"sync"
)

// raw is a slice of a document already checked for JSON syntax and
// duplicate names. Descend only into values the current check needs.
type raw []byte

func (r raw) kind() jsontext.Kind { return jsontext.Value(r).Kind() }

func (r raw) scalar() any {
	switch r.kind() {
	case '"':
		s, _ := jsontext.AppendUnquote(nil, r)
		return string(s)
	case '0':
		f, _ := strconv.ParseFloat(string(r), 64)
		return f
	case 't', 'f':
		return r[0] == 't'
	}
	return nil
}

// Child slices extend to the end of the same backing array, so their
// capacity tells us where they start without a second index of the input.
func (r raw) start(child raw) int { return cap(r) - cap(child) }

func (r raw) end(child raw) int { return r.start(child) + len(child) }

func (r raw) field(key string) raw {
	for name, value := range r.members {
		if name == key {
			return value
		}
	}
	return nil
}

func (r raw) members(yield func(string, raw) bool) {
	if r.kind() != '{' {
		return
	}
	d := r.decoder()
	defer d.release()
	_, _ = d.ReadToken()
	for d.PeekKind() != '}' {
		name, _ := d.ReadToken()
		if !yield(name.String(), r.next(d)) {
			return
		}
	}
}

func (r raw) items(yield func(int, raw) bool) {
	if r.kind() != '[' {
		return
	}
	d := r.decoder()
	defer d.release()
	_, _ = d.ReadToken()
	for i := 0; d.PeekKind() != ']'; i++ {
		if !yield(i, r.next(d)) {
			return
		}
	}
}

// ReadValue expires on the next read. Slice the original bytes instead.
func (r raw) next(d *cursor) raw {
	v, _ := d.ReadValue()
	end := int(d.InputOffset())
	return r[end-len(v) : end]
}

// Reuse the decoder across siblings. A document can have millions of
// single-field objects, each much smaller than a decoder.
type cursor struct {
	jsontext.Decoder
	buf bytes.Buffer
}

var cursors = sync.Pool{New: func() any { return new(cursor) }}

func (r raw) decoder() *cursor {
	c := cursors.Get().(*cursor)
	c.buf = *bytes.NewBuffer(r)
	c.Reset(&c.buf, jsontext.AllowDuplicateNames(true))
	return c
}

func (c *cursor) release() {
	c.buf = bytes.Buffer{}
	c.Reset(&c.buf)
	cursors.Put(c)
}
