package condition

import (
	"errors"
	"strings"
)

// Selection is a name and the byte offsets of its segments. Key holds
// a literal key, Computed the name of a computed key.
type Selection struct {
	Names    []string
	At       []int
	Key      *Literal
	Computed string
}

// Literal is a string at byte offset At. Of identifies a built-in name's
// IDs. Variable names a variable compared with the string.
type Literal struct {
	Value    string
	At       int
	Of       IDKind
	Variable []string
}

// IDKind is what an ID names.
type IDKind string

// The kinds of ID a name's values are (Format 10.1).
const (
	CharacterID IDKind = "character"
	LocationID  IDKind = "location"
	ScenarioID  IDKind = "scenario"
	OpeningID   IDKind = "opening"
	OwnerID     IDKind = "owner"
)

var idNames = map[string]IDKind{
	"char": CharacterID, "player": CharacterID, "self": OwnerID,
	"scenario": ScenarioID, "opening": OpeningID, "scene.location": LocationID,
	"scene.players": CharacterID, "scene.present": CharacterID, "scene.within": LocationID,
}

// Uses returns variable selections and string literals, excluding hit's
// keywords. A literal tested for map membership is a key of the selection.
func Uses(expr string) ([]Selection, []Literal, error) {
	x := Parse(expr)
	if x == nil {
		return nil, nil, errors.New("condition: invalid expression")
	}
	var u uses
	u.visit(x, nil)
	return u.selections, u.literals, nil
}

type uses struct {
	selections []Selection
	literals   []Literal
}

func (u *uses) visit(x, compared *Program) {
	if x == nil {
		return
	}
	switch x.op {
	case "name":
		s := x.value.(*Selection)
		if len(s.Names) > 1 && s.Names[0] != "scene" {
			u.selections = append(u.selections, *s)
		}
	case "literal":
		if value, ok := x.value.(string); ok {
			l := Literal{At: x.at, Value: value}
			if compared != nil && compared.op == "name" {
				name := compared.value.(*Selection)
				l.Of = idNames[strings.Join(name.Names, ".")]
				if len(name.Names) > 1 && name.Names[0] != "scene" {
					l.Variable = name.Names
				}
			}
			u.literals = append(u.literals, l)
		}
	case "list":
		for _, item := range x.value.([]*Program) {
			u.visit(item, compared)
		}
	case "==", "!=", "in":
		if x.op == "in" && x.left.op == "literal" && x.right.op == "name" {
			s := x.right.value.(*Selection)
			if key, ok := x.left.value.(string); ok && len(s.Names) > 1 && s.Names[0] != "scene" && s.Key == nil && s.Computed == "" {
				s.Key = &Literal{At: x.left.at, Value: key}
				u.selections = append(u.selections, *s)
				return
			}
		}
		u.visit(x.left, x.right)
		u.visit(x.right, x.left)
	default:
		u.visit(x.left, nil)
		u.visit(x.right, nil)
	}
}
