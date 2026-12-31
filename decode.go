package troupe

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"math"
	"reflect"
	"strconv"
)

// maxSafeInteger bounds integer fields and int values (Format 2.2, 8.5).
const maxSafeInteger = 1<<53 - 1

// lenient decodes into the typed model whatever read without UNREADABLE.
// A value of the wrong type reads as absent for the remaining checks.
var lenient json.Options

func init() {
	// Set here, since decodeField refers to it.
	lenient = json.WithUnmarshalers(json.UnmarshalFromFunc(decodeField))
}

// decode decodes a document's bytes into v, a pointer to the typed model.
func decode(data []byte, v any) {
	if err := json.Unmarshal(data, v, lenient); err != nil {
		panic("troupe: decoding the typed model: " + err.Error())
	}
}

// decodeField decodes the next value into v, leaving v unset when the value
// has the wrong type, so it reads as absent. It returns errors.ErrUnsupported
// for the default decoding where that is lenient already.
func decodeField(dec *jsontext.Decoder, v any) error {
	if dec.PeekKind() == 'n' {
		return dec.SkipValue() // null is never a value of a field (Format 2.2)
	}
	switch v := v.(type) {
	case *jsontext.Value:
		return errors.ErrUnsupported
	case *string:
		return expect(dec, '"')
	case *bool, **bool:
		if k := dec.PeekKind(); k != 't' && k != 'f' {
			return dec.SkipValue()
		}
		return errors.ErrUnsupported
	case *int:
		n, err := readInt(dec)
		if i, ok := toInt(n); ok {
			*v = i
		}
		return err
	case *int64:
		n, err := readInt(dec)
		if n != nil {
			*v = *n
		}
		return err
	case **int:
		n, err := readInt(dec)
		if i, ok := toInt(n); ok {
			*v = &i
		}
		return err
	case **int64:
		n, err := readInt(dec)
		*v = n
		return err
	case **[]string:
		return expect(dec, '[')
	case **float64:
		return expect(dec, '0')
	case *Audience:
		if dec.PeekKind() == '"' {
			tok, err := dec.ReadToken()
			if err == nil && tok.String() == "everyone" {
				*v = Audience{"everyone"}
			}
			return err
		}
		return json.UnmarshalDecode(dec, (*[]string)(v), lenient)
	case *Part:
		return decodePart(dec, v)
	}
	rv := reflect.ValueOf(v).Elem()
	switch rv.Kind() {
	case reflect.Struct:
		return expect(dec, '{')
	case reflect.Slice:
		// Leave malformed items at their zero value so the checks still
		// see every sibling at its original index (Format 15.3).
		return expect(dec, '[')
	case reflect.Map:
		return decodeMap(dec, rv)
	}
	return errors.ErrUnsupported
}

// expect skips the next value unless it has kind k.
func expect(dec *jsontext.Decoder, k jsontext.Kind) error {
	if dec.PeekKind() != k {
		return dec.SkipValue()
	}
	return errors.ErrUnsupported
}

// readInt reads the next value as an integer: a number whose nearest double
// is one within ±(2^53 − 1), however it is written (Format 2.2). It returns
// nil for any other value, which fails the schema.
func readInt(dec *jsontext.Decoder) (*int64, error) {
	val, err := dec.ReadValue()
	if err != nil || val.Kind() != '0' {
		return nil, err
	}
	f, _ := strconv.ParseFloat(string(val), 64)
	if f != math.Trunc(f) || math.Abs(f) > maxSafeInteger {
		return nil, nil
	}
	n := int64(f)
	return &n, nil
}

// toInt converts n to an int, unless it is nil or too large.
func toInt(n *int64) (int, bool) {
	if n == nil || int64(int(*n)) != *n {
		return 0, false
	}
	return int(*n), true
}

// decodeMap decodes the next value into m, leaving out members of the wrong
// type.
func decodeMap(dec *jsontext.Decoder, m reflect.Value) error {
	if dec.PeekKind() != '{' {
		return dec.SkipValue()
	}
	if _, err := dec.ReadToken(); err != nil {
		return err
	}
	out := reflect.MakeMap(m.Type())
	for dec.PeekKind() != '}' {
		tok, err := dec.ReadToken()
		if err != nil {
			return err
		}
		name := tok.String()
		if k := dec.PeekKind(); k == 'n' || m.Type().Elem().Kind() == reflect.String && k != '"' {
			if err := dec.SkipValue(); err != nil {
				return err
			}
			continue
		}
		elem := reflect.New(m.Type().Elem())
		if err := json.UnmarshalDecode(dec, elem.Interface(), lenient); err != nil {
			return err
		}
		out.SetMapIndex(reflect.ValueOf(name), elem.Elem())
	}
	if _, err := dec.ReadToken(); err != nil {
		return err
	}
	m.Set(out)
	return nil
}

// partFields decodes a Part's fields without decodePart.
type partFields Part

// decodePart decodes a part, keeping only the fields of the interface its
// type selects (Format 13).
func decodePart(dec *jsontext.Decoder, p *Part) error {
	if dec.PeekKind() != '{' {
		return dec.SkipValue()
	}
	if err := json.UnmarshalDecode(dec, (*partFields)(p), lenient); err != nil {
		return err
	}
	switch p.Type {
	case "image", "audio", "video":
		p.Text = ""
	default:
		p.Src, p.Alt = "", ""
	}
	return nil
}
