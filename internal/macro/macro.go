// Package macro parses text with macros (Format 9).
package macro

import (
	"iter"
	"regexp"
	"slices"
	"strings"
)

// Kind is the kind of a Token.
type Kind int

// The kinds of token. A comment is no token.
const (
	Text Kind = iota
	Char
	Player
	State
	Location
	Present
	Players
	Random
)

// Token is literal text or a macro. Offsets are bytes from the start of
// the original text, even inside an option.
type Token struct {
	Kind     Kind
	Text     string // literal text with escapes resolved, or the macro as written
	Offset   int
	Path     []string // variable name, including its namespace
	Key      string   // literal key, if any
	KeyAt    int      // position of a literal key, zero for none
	Computed string   // char or player for a computed key
	Options  [][]Token
}

var authorID = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

var reserved = []string{
	"as", "break", "const", "continue", "else", "false", "for", "function", "if", "import",
	"in", "let", "loop", "namespace", "null", "package", "return", "true", "var", "void", "while",
}

// IsAuthorID reports whether s fits the grammar and isn't reserved (Format 2.3).
func IsAuthorID(s string) bool {
	return authorID.MatchString(s) && !slices.Contains(reserved, s)
}

// Quoted reads a quoted string at the start of s and returns its value
// and byte length, zero if invalid (Format 10.2).
func Quoted(s string) (string, int) {
	if len(s) == 0 || s[0] != '\'' && s[0] != '"' {
		return "", 0
	}
	var b strings.Builder
	start := 1
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case s[0]:
			if start == 1 {
				return s[1:i], i + 1
			}
			b.WriteString(s[start:i])
			return b.String(), i + 1
		case '\\':
			if i+1 == len(s) || !strings.ContainsRune(`\'"`, rune(s[i+1])) {
				return "", 0
			}
			b.WriteString(s[start:i])
			i++
			start = i
		case '\n', '\r':
			return "", 0
		case 0xe2:
			if strings.HasPrefix(s[i:], "\u2028") || strings.HasPrefix(s[i:], "\u2029") {
				return "", 0
			}
		}
	}
	return "", 0
}

// Parse returns the tokens of text and reports an invalid reserved form.
func Parse(text string) (tokens []Token, invalid bool) {
	s := scanner{text: text}
	tokens, ok := s.scan(false)
	return tokens, !ok
}

// All visits tokens including those inside every option in source order.
func All(tokens []Token) iter.Seq[Token] {
	return func(yield func(Token) bool) {
		for _, t := range tokens {
			if !yield(t) {
				return
			}
			for _, option := range t.Options {
				for _, inner := range option {
					if !yield(inner) {
						return
					}
				}
			}
		}
	}
}

type scanner struct {
	text string
	i    int
}

func (s *scanner) eat(prefix string) bool {
	if strings.HasPrefix(s.text[s.i:], prefix) {
		s.i += len(prefix)
		return true
	}
	return false
}

// scan consumes ordinary text, stopping before a delimiter in an option.
// A failed reserved form ends the scan: searching for its closing delimiter
// again at every inner {{ could take quadratic time.
func (s *scanner) scan(option bool) ([]Token, bool) {
	var tokens []Token
	start := s.i
	flush := func(end int) {
		if start < end {
			tokens = append(tokens, Token{Kind: Text, Text: s.text[start:end]})
		}
	}
	for s.i < len(s.text) {
		at := s.i
		rest := s.text[at:]
		if option && (strings.HasPrefix(rest, "::") || strings.HasPrefix(rest, "}}")) {
			break
		}
		switch {
		case s.eat(`\\`), s.eat(`\{{`):
			flush(at)
			start = at + 1
		case s.eat("{{"):
			t := Token{Offset: at}
			switch {
			case s.eat("char}}"):
				t.Kind = Char
			case s.eat("player}}"):
				t.Kind = Player
			case s.eat("//"):
				n := strings.Index(s.text[s.i:], "}}")
				if n < 0 {
					return nil, false
				}
				s.i += n + 2
			case s.eat("scene."):
				switch {
				case s.eat("present}}"):
					t.Kind = Present
				case s.eat("players}}"):
					t.Kind = Players
				case s.eat("location}}"):
					t.Kind = Location
				default:
					return nil, false
				}
			case s.eat("random::"):
				if option || !s.random(&t) {
					return nil, false
				}
			case s.eat("own."), s.eat("state."), s.eat("characters."), s.eat("worlds."):
				if !s.variable(&t, s.text[at+2:s.i-1]) {
					return nil, false
				}
			default:
				// An unknown form keeps only the first { (Format 9).
				s.i = at + 1
				continue
			}
			flush(at)
			start = s.i
			if t.Kind != Text {
				t.Text = s.text[at:s.i]
				tokens = append(tokens, t)
			}
		default:
			s.i++
		}
	}
	flush(s.i)
	return tokens, true
}

func (s *scanner) random(t *Token) bool {
	t.Kind = Random
	for {
		start := s.i
		option, ok := s.scan(true)
		if !ok || start == s.i {
			return false
		}
		t.Options = append(t.Options, option)
		if !s.eat("::") {
			return len(t.Options) >= 2 && s.eat("}}")
		}
	}
}

func (s *scanner) id() string {
	start := s.i
	s.i += IDLength(s.text[start:])
	return s.text[start:s.i]
}

// IDLength returns the length of the leading run of author ID characters,
// even when the full token isn't a valid ID.
func IDLength(s string) int {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' {
			return i
		}
	}
	return len(s)
}

func (s *scanner) variable(t *Token, prefix string) bool {
	t.Kind = State
	t.Path = []string{prefix}
	if prefix == "characters" || prefix == "worlds" {
		id := s.id()
		if !IsAuthorID(id) || !s.eat(".") {
			return false
		}
		t.Path = append(t.Path, id)
	}
	id := s.id()
	if !IsAuthorID(id) {
		return false
	}
	t.Path = append(t.Path, id)
	switch {
	case s.eat("."):
		t.KeyAt = s.i
		t.Key = s.id()
		if !IsAuthorID(t.Key) || t.Key == "char" || t.Key == "player" {
			return false
		}
	case s.eat("["):
		if key, n := Quoted(s.text[s.i:]); n != 0 {
			t.KeyAt = s.i + 1
			t.Key = key
			s.i += n
		} else {
			t.Computed = s.id()
			if t.Computed != "char" && t.Computed != "player" {
				return false
			}
		}
		if !s.eat("]") {
			return false
		}
	}
	return s.eat("}}")
}
