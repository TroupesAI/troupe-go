package troupe

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
)

// WriteSession writes a checked session as JSON Lines (Format 11, 15.1).
// Leave Header.Troupe empty for Version. Pass nil for a standalone file
// or the paths of the other package files for session.jsonl. It leaves s
// unchanged and writes nothing if a check fails. If w fails, discard the
// incomplete output.
func WriteSession(w io.Writer, s *Session, files []string) error {
	return writeSessionAs(w, s, files, Version)
}

func writeSessionAs(w io.Writer, s *Session, files []string, version string) error {
	header := s.Header
	header.Troupe = writeVersion(header.Troupe, version)
	rd := reader{version: version}
	if files != nil {
		rd = packageReader(version, "session.jsonl", files)
	}
	// Check one line at a time before committing any bytes. Encoding
	// twice avoids holding another whole session in memory.
	for _, writing := range []bool{false, true} {
		size := 0
		for i := -1; i < len(s.Messages); i++ {
			var v any = &header
			if i >= 0 {
				v = &s.Messages[i]
			}
			data, err := json.Marshal(v, json.Deterministic(true), jsontext.CanonicalizeRawFloats(writing))
			if err != nil {
				return fmt.Errorf("troupe: cannot encode session line %d", i+2)
			}
			if writing {
				if _, err := w.Write(append(data, '\n')); err != nil {
					return err
				}
				continue
			}
			// Validate the encoded fields, including anything supplied by Unknown.
			if i < 0 {
				rd.document(data, 1, headerDoc, new(SessionHeader))
			} else {
				rd.document(data, i+2, messageDoc, new(Message))
			}
			if len(rd.diags) > 0 {
				return fmt.Errorf("troupe: %s on session line %d", rd.diagnostics()[0].Code, i+2)
			}
			// Writers spell integer values without a fraction or exponent
			// (Format 2.2). Canonicalizing before validation could saturate
			// a number outside the range of a double.
			line := jsontext.Value(data)
			if err := line.Format(jsontext.CanonicalizeRawFloats(true), jsontext.AllowDuplicateNames(true)); err != nil {
				return fmt.Errorf("troupe: cannot encode session line %d", i+2)
			}
			if size += len(line) + 1; size > maxSessionSize || len(line) > maxStorySize {
				return errors.New("troupe: session exceeds its size limits")
			}
		}
		if !writing {
			rd.checkHead()
			if len(rd.diags) > 0 {
				return fmt.Errorf("troupe: %s on session line 1", rd.diagnostics()[0].Code)
			}
		}
	}
	return nil
}
