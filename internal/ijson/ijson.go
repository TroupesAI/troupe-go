// Package ijson reads I-JSON (RFC 7493) as Format 2.2 requires.
package ijson

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"io"
	"math"
	"strconv"
	"strings"
)

// MaxDepth is the deepest nesting of objects and arrays allowed (Format 14).
const MaxDepth = 64

// Error reports input that isn't one I-JSON value, at the value being read.
type Error struct {
	Pointer jsontext.Pointer
}

func (e *Error) Error() string {
	return "ijson: not I-JSON at " + strconv.Quote(string(e.Pointer))
}

// Check accepts exactly one I-JSON value nested at most MaxDepth deep.
// It reports whether any number has a fraction or exponent.
// jsontext rejects invalid UTF-8, unpaired surrogates, duplicate names and
// malformed numbers. Even opaque values must pass every check (Format 2.2).
func Check(data []byte) (bool, *Error) {
	floats := false
	dec := jsontext.NewDecoder(bytes.NewBuffer(data))
	for {
		tok, err := dec.ReadToken()
		if err != nil {
			return false, fail(dec, err)
		}
		switch tok.Kind() {
		case '"':
			if hasNoncharacter(tok.String()) {
				return false, fail(dec, nil)
			}
		case '0':
			number := tok.String()
			floats = floats || strings.ContainsAny(number, ".eE")
			f, _ := strconv.ParseFloat(number, 64)
			if math.IsInf(f, 0) {
				return false, fail(dec, nil)
			}
		case '{', '[':
			if dec.StackDepth() > MaxDepth {
				return false, fail(dec, nil)
			}
		}
		if dec.StackDepth() == 0 {
			break
		}
	}
	if _, err := dec.ReadToken(); !errors.Is(err, io.EOF) {
		return false, fail(dec, err)
	}
	return floats, nil
}

// fail returns an Error at the decoder's position, or at the position a
// syntax error gives, which is more precise.
func fail(dec *jsontext.Decoder, err error) *Error {
	if se, ok := errors.AsType[*jsontext.SyntacticError](err); ok {
		return &Error{Pointer: se.JSONPointer}
	}
	return &Error{Pointer: dec.StackPointer()}
}

// hasNoncharacter reports whether s holds U+FDD0 to U+FDEF, or the last two
// code points of any plane.
func hasNoncharacter(s string) bool {
	// Every noncharacter starts with a byte from 0xEF in UTF-8.
	i := 0
	for i < len(s) && s[i] < 0xEF {
		i++
	}
	s = s[i:]
	for _, r := range s {
		if r >= 0xFDD0 && r <= 0xFDEF || r&0xFFFE == 0xFFFE {
			return true
		}
	}
	return false
}
