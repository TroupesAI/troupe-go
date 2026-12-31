// Package keywords matches entry keywords against text (Format 7.2).
package keywords

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Keyword is a keyword folded for matching against folded text.
type Keyword struct {
	text        string
	left, right bool
}

// Compile removes one star from each end before folding.
func Compile(s string) Keyword {
	s, l := strings.CutPrefix(s, "*")
	s, r := strings.CutSuffix(s, "*")
	return Keyword{Fold(s), l, r}
}

// Match reports whether a contiguous span of folded text matches k.
func (k Keyword) Match(text string) bool {
	if k.text == "" {
		return false
	}
	for i := 0; ; {
		j := strings.Index(text[i:], k.text)
		if j < 0 {
			return false
		}
		start := i + j
		end := start + len(k.text)
		if (k.left || boundary(text, start, true)) && (k.right || boundary(text, end, false)) {
			return true
		}
		i = start + 1
	}
}

func boundary(text string, i int, start bool) bool {
	left, _ := utf8.DecodeLastRuneInString(text[:i])
	right, _ := utf8.DecodeRuneInString(text[i:])
	if !start && unicode.IsMark(right) || start && unicode.Is(unicode.Hangul, left) && unicode.Is(unicode.Hangul, right) {
		return false
	}
	return !word(left) || !word(right) || free(left) || free(right)
}

func word(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsNumber(r)
}

func free(r rune) bool {
	return r == 'ー' || r >= utf8.RuneSelf && unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Bopomofo,
		unicode.Yi, unicode.Hangul, unicode.Thai, unicode.Lao, unicode.Khmer, unicode.Myanmar, unicode.Tibetan,
		unicode.Tai_Le, unicode.New_Tai_Lue, unicode.Tai_Tham, unicode.Tai_Viet, unicode.Javanese,
		unicode.Balinese, unicode.Batak, unicode.Cham)
}

// Fold applies keyword folding in the order specified by Format 7.2.
func Fold(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Variation_Selector, r) {
			return -1
		}
		return r
	}, s)
	return strings.Map(func(r rune) rune {
		if r < utf8.RuneSelf {
			if r >= 'a' && r <= 'z' {
				return r - 'a' + 'A'
			}
			return r
		}
		switch r {
		case '‘', '’', 'ʼ', '׳':
			return '\''
		case '‐':
			return '-'
		case '\u0640':
			return -1
		}
		if (r >= 0x0591 && r <= 0x05c7 || r >= 0x0610 && r <= 0x06ed) && unicode.IsMark(r) {
			return -1
		}
		// A representative of each simple-fold orbit suffices. Prefer
		// letters to marks: U+0345 folds to a letter at a word boundary.
		least := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			if (f < least || unicode.IsMark(least)) && !unicode.IsMark(f) {
				least = f
			}
		}
		return least
	}, nfkc(s))
}

// x/text inserts U+034F for stream safety after 30 non-starters.
// Keep authored joiners, which are normalization boundaries, and redo
// the ordering and composition across any inserted ones (Format 7.2).
func nfkc(s string) string {
	const joiner = "\u034f"
	if strings.Contains(s, joiner) {
		parts := strings.Split(s, joiner)
		for i, part := range parts {
			parts[i] = nfkc(part)
		}
		return strings.Join(parts, joiner)
	}
	folded := norm.NFKC.String(s)
	if !strings.Contains(folded, joiner) {
		return folded
	}

	type char struct {
		r     rune
		class uint8
	}
	d := norm.NFKD.String(s)
	var chars []char
	start := 0
	order := func() {
		slices.SortStableFunc(chars[start:], func(a, b char) int { return cmp.Compare(a.class, b.class) })
	}
	for i, r := range d {
		if r == '\u034f' {
			continue
		}
		class := norm.NFD.PropertiesString(d[i:]).CCC()
		if class == 0 {
			order()
			start = len(chars) + 1
		}
		chars = append(chars, char{r, class})
	}
	order()
	var out []rune
	starter := -1
	var last uint8
	for _, c := range chars {
		if starter >= 0 && (last == 0 || last < c.class) {
			pair := norm.NFC.String(string(out[starter]) + string(c.r))
			if r, n := utf8.DecodeRuneInString(pair); n == len(pair) {
				out[starter] = r
				continue
			}
		}
		if c.class == 0 {
			starter = len(out)
		}
		last = c.class
		out = append(out, c.r)
	}
	return string(out)
}
