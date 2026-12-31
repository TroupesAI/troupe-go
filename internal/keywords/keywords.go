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

// Matcher shares results between keywords and hit() for one evaluation
// of the folded parts. Separate evaluations can run concurrently.
func Matcher(parts []string) func(string) bool {
	cache := map[string]bool{}
	var filter *trigrams
	var scanned int
	return func(keyword string) bool {
		if found, ok := cache[keyword]; ok {
			return found
		}
		k := compile(keyword)
		// Small chats and a handful of searches cost less to scan directly.
		if filter == nil && scanned >= 1<<20 && len(cache) >= 4 && len(k.text) >= 3 {
			filter = index(parts)
		}
		mask := filter.candidates(k.text)
		found := false
		if mask != 0 {
			for i, text := range parts {
				if mask&(1<<(i%64)) == 0 {
					continue
				}
				if k.match(text) {
					found = true
					break
				}
				scanned += len(text)
			}
		}
		if len(cache) == 8192 {
			clear(cache)
		}
		cache[keyword] = found
		return found
	}
}

// Every three-byte span of a match occurs in the same folded part.
// Hash collisions and parts sharing a bit only cause extra exact scans.
type trigrams [1 << 16]uint64

func hash(s string) uint32 {
	x := uint32(s[0])<<16 | uint32(s[1])<<8 | uint32(s[2])
	return (x * 0x9e3779b1) >> 16
}

func index(parts []string) *trigrams {
	t := new(trigrams)
	for i, text := range parts {
		bit := uint64(1) << (i % 64)
		for j := 0; j+3 <= len(text); j++ {
			t[hash(text[j:])] |= bit
		}
	}
	return t
}

func (t *trigrams) candidates(text string) uint64 {
	if text == "" {
		return 0
	}
	mask := ^uint64(0)
	if t != nil {
		for i := 0; i+3 <= len(text) && mask != 0; i++ {
			mask &= t[hash(text[i:])]
		}
	}
	return mask
}

type keyword struct {
	text        string
	left, right bool
}

func compile(s string) keyword {
	s, l := strings.CutPrefix(s, "*")
	s, r := strings.CutSuffix(s, "*")
	return keyword{Fold(s), l, r}
}

func (k keyword) match(text string) bool {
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
