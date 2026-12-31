// Package condition parses, checks and evaluates conditions (Format 10).
package condition

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TroupesAI/troupe-go/internal/macro"
)

// Kind describes what an expression may produce. Zero means a check error.
type Kind uint8

// The kinds of values in conditions. Deferred lets session entries pass a
// check that needs a story to resolve a variable's type (Format 10.2).
const (
	Bool Kind = 1 << iota
	Int
	String
	bools
	ints
	Strings
	Map
	scalar   = Bool | Int | String
	list     = bools | ints | Strings
	Deferred = scalar | Strings | Map
)

// Program is a condition's parse tree.
type Program struct {
	op          string
	left, right *Program
	value       any // a literal, list of literals, hit argument or Selection
	at          int // string literal's byte offset
}

// Parse reads a condition. A syntax or nesting error returns nil.
func Parse(expr string) *Program {
	p := parser{text: expr}
	p.next()
	x := p.expression(1, 0)
	if p.i != len(expr) || p.token != "" {
		return nil
	}
	return x
}

type parser struct {
	text     string
	i, start int
	token    string
}

func (p *parser) next() {
	for p.i < len(p.text) {
		switch p.text[p.i] {
		case ' ', '\t', '\n', '\r':
			p.i++
			continue
		case 0xe2:
			if strings.HasPrefix(p.text[p.i:], "\u2028") || strings.HasPrefix(p.text[p.i:], "\u2029") {
				p.i += 3
				continue
			}
		}
		break
	}
	p.start = p.i
	s := p.text[p.i:]
	if len(s) == 0 {
		p.token = ""
		return
	}
	p.i++
	switch c := s[0]; {
	case c >= 'a' && c <= 'z':
		p.i = p.start + macro.IDLength(s)
	case c >= '0' && c <= '9':
		for p.i < len(p.text) && p.text[p.i] >= '0' && p.text[p.i] <= '9' {
			p.i++
		}
	case len(s) >= 2:
		switch s[:2] {
		case "==", "!=", "<=", ">=", "&&", "||":
			p.i++
		}
	}
	p.token = p.text[p.start:p.i]
}

func (p *parser) take(t string) bool {
	if p.token != t {
		return false
	}
	p.next()
	return true
}

func precedence(op string) int {
	switch op {
	case "||":
		return 1
	case "&&":
		return 2
	case "==", "!=", "<", "<=", ">", ">=", "in":
		return 3
	case "%":
		return 4
	}
	return 0
}

func (p *parser) expression(minimum, depth int) *Program {
	x := p.unary(depth)
	for x != nil {
		op := p.token
		prec := precedence(op)
		if prec < minimum {
			break
		}
		p.next()
		var y *Program
		if op == "%" {
			y = p.integer()
			if y == nil || y.value == int64(0) {
				return nil
			}
		} else {
			y = p.expression(prec+1, depth)
			if y == nil {
				return nil
			}
		}
		x = &Program{op: op, left: x, right: y}
		// Neither % nor comparisons may be chained (Format 10.2).
		if prec >= 3 && precedence(p.token) >= prec {
			return nil
		}
	}
	return x
}

func (p *parser) unary(depth int) *Program {
	if depth > 32 { // Format 14
		return nil
	}
	switch {
	case p.take("!"):
		if x := p.unary(depth + 1); x != nil {
			return &Program{op: "!", left: x}
		}
	case p.take("("):
		x := p.expression(1, depth+1)
		if p.take(")") {
			return x
		}
	case p.take("["):
		var items []*Program
		if !p.take("]") {
			for {
				item := p.literal()
				if item == nil {
					return nil
				}
				items = append(items, item)
				if !p.take(",") {
					break
				}
			}
			if !p.take("]") {
				return nil
			}
		}
		return &Program{op: "list", value: items}
	case p.token == "size" || p.token == "hit":
		fn := p.token
		p.next()
		if !p.take("(") {
			return nil
		}
		if fn == "size" {
			if name := p.name(); name != nil && p.take(")") {
				return &Program{op: fn, left: name}
			}
		} else if s := p.quoted(); s != nil && p.take(")") {
			s.op = fn
			return s
		}
	case macro.IsAuthorID(p.token):
		return p.name()
	default:
		return p.literal()
	}
	return nil
}

func (p *parser) integer() *Program {
	n, err := strconv.ParseUint(p.token, 10, 53)
	if err != nil {
		return nil
	}
	p.next()
	return &Program{op: "literal", value: int64(n)}
}

func (p *parser) quoted() *Program {
	value, n := macro.Quoted(p.text[p.start:])
	if n == 0 {
		return nil
	}
	x := &Program{op: "literal", value: value, at: p.start + 1}
	p.i = p.start + n
	p.next()
	return x
}

func (p *parser) literal() *Program {
	switch p.token {
	case "true", "false":
		v := p.token == "true"
		p.next()
		return &Program{op: "literal", value: v}
	case "'", `"`:
		return p.quoted()
	}
	neg := p.take("-")
	x := p.integer()
	if neg && x != nil {
		x.value = -x.value.(int64)
	}
	return x
}

func (p *parser) name() *Program {
	var s Selection
	n := 1
	switch p.token {
	case "characters", "worlds":
		n = 3
	case "own", "state", "scene":
		n = 2
	}
	for range n {
		if len(s.Names) > 0 && !p.take(".") || !macro.IsAuthorID(p.token) {
			return nil
		}
		s.Names = append(s.Names, p.token)
		s.At = append(s.At, p.start)
		p.next()
	}
	if n > 1 && s.Names[0] != "scene" {
		switch {
		case p.take("."):
			if !macro.IsAuthorID(p.token) || p.token == "char" || p.token == "player" {
				return nil
			}
			s.Key = &Literal{Value: p.token, At: p.start}
			p.next()
		case p.take("["):
			switch p.token {
			case "char", "player":
				s.Computed = p.token
				p.next()
			default:
				x := p.quoted()
				if x == nil {
					return nil
				}
				s.Key = &Literal{Value: x.value.(string), At: x.at}
			}
			if !p.take("]") {
				return nil
			}
		}
	}
	return &Program{op: "name", value: &s}
}

// Valid checks the entire expression, including operands that would not
// affect its result. lookup gives the type of each variable read.
func (x *Program) Valid(lookup func(*Selection) Kind) bool {
	return x != nil && x.kind(lookup)&Bool != 0
}

func (x *Program) kind(lookup func(*Selection) Kind) Kind {
	switch x.op {
	case "literal":
		switch x.value.(type) {
		case bool:
			return Bool
		case int64:
			return Int
		default:
			return String
		}
	case "name":
		name := x.value.(*Selection)
		switch strings.Join(name.Names, ".") {
		case "round", "elapsed", "hour", "weekday":
			return Int
		case "opening", "scenario", "char", "player", "self", "scene.location":
			return String
		case "scene.present", "scene.players", "scene.within":
			return Strings
		}
		if len(name.Names) == 1 || name.Names[0] == "scene" {
			return 0
		}
		return lookup(name)
	case "hit":
		return Bool
	case "list":
		k := scalar
		for _, item := range x.value.([]*Program) {
			k &= item.kind(lookup)
		}
		return k << 3
	}
	a := x.left.kind(lookup)
	switch x.op {
	case "!":
		return a & Bool
	case "size":
		if a&(list|Map) != 0 {
			return Int
		}
		return 0
	case "%":
		return a & Int
	}
	b := x.right.kind(lookup)
	switch x.op {
	case "&&", "||":
		return a & b & Bool
	case "==", "!=":
		if a&b&scalar != 0 {
			return Bool
		}
	case "in":
		if (a&scalar)<<3&b != 0 || a&String != 0 && b&Map != 0 {
			return Bool
		}
	case "<", "<=", ">", ">=":
		if a&b&Int != 0 {
			return Bool
		}
	}
	return 0
}

// Eval evaluates a checked program. resolve gives each name's value,
// nil for absent. An error left at the end is false (Format 10.2).
func (x *Program) Eval(resolve func(*Selection) any, hit func(string) bool) bool {
	return x.eval(resolve, hit) == true
}

func (x *Program) eval(resolve func(*Selection) any, hit func(string) bool) any {
	switch x.op {
	case "literal", "list":
		return x.value
	case "name":
		return resolve(x.value.(*Selection))
	case "hit":
		return hit(x.value.(string))
	}
	a := x.left.eval(resolve, hit)
	if x.op == "&&" || x.op == "||" {
		// Either operand can decide the result despite an error in the other.
		deciding := x.op == "||"
		if a == deciding {
			return deciding
		}
		b := x.right.eval(resolve, hit)
		if b == deciding {
			return deciding
		}
		if a == nil || b == nil {
			return nil
		}
		return !deciding
	}
	if a == nil {
		return nil
	}
	switch x.op {
	case "!":
		return !a.(bool)
	case "size":
		switch v := a.(type) {
		case []string:
			return int64(len(v))
		case map[string]any:
			return int64(len(v))
		}
	}
	b := x.right.eval(resolve, hit)
	if b == nil {
		return nil
	}
	switch x.op {
	case "%":
		return a.(int64) % b.(int64)
	case "==":
		return a == b
	case "!=":
		return a != b
	case "<":
		return a.(int64) < b.(int64)
	case "<=":
		return a.(int64) <= b.(int64)
	case ">":
		return a.(int64) > b.(int64)
	case ">=":
		return a.(int64) >= b.(int64)
	case "in":
		switch v := b.(type) {
		case []*Program:
			return slices.ContainsFunc(v, func(item *Program) bool { return item.value == a })
		case []string:
			return slices.Contains(v, a.(string))
		case map[string]any:
			_, ok := v[a.(string)]
			return ok
		}
	}
	return nil
}
