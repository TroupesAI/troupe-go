package troupe

import (
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/TroupesAI/troupe-go/internal/macro"
)

// The errors CheckID's and RenameID's errors wrap, one for each way they
// refuse.
var (
	// ErrBadPointer is for a pointer that names no list or object they take.
	ErrBadPointer = errors.New("bad pointer")
	// ErrIDInvalid is for an ID that doesn't fit the grammar or is reserved
	// (Format 2.3).
	ErrIDInvalid = errors.New("not a valid ID")
	// ErrIDTaken is for an ID another object has where it must be unique
	// (Format 2.3).
	ErrIDTaken = errors.New("the ID is taken")
)

// CheckID reports whether an object added to the list at JSON Pointer
// list can take id (Format 2.3). Use a list of characters, worlds, scenarios,
// locations, entries, variables or openings, or a cast for a new seat.
// The error wraps ErrBadPointer, ErrIDInvalid or ErrIDTaken.
func (st *Story) CheckID(list, id string) error {
	sc, ok := st.idScope(jsontext.Pointer(list))
	if !ok {
		return fmt.Errorf("troupe: %w: %q names no list of objects with IDs", ErrBadPointer, list)
	}
	return sc.check(id)
}

// Format 2.3 also reserves "you" except for seats and session characters.
var reservedOwnerIDs = []string{"char", "player", "narrator", "everyone", "session"}

// idScope is a list of a story whose objects have author IDs, and what their
// IDs must avoid (Format 2.3).
type idScope struct {
	kind string // the kind of object, such as "character"
	// objects are the list's objects, as *Character, *World, *Scenario,
	// *CastMember, *Location, *Entry, *Variable or *Opening, and ids their ID fields.
	objects []any
	ids     []*string
	owner   bool
	// taken holds the ID fields of the objects with each ID among those the
	// list's objects must be unique among, theirs included.
	taken map[string][]*string
}

// idScope returns the scope of the list at p, as CheckID names lists, and
// reports whether there is one.
func (st *Story) idScope(p jsontext.Pointer) (*idScope, bool) {
	if !p.IsValid() {
		return nil, false
	}
	sc := &idScope{taken: map[string][]*string{}}
	var (
		characterID = func(c *Character) *string { return &c.ID }
		worldID     = func(w *World) *string { return &w.ID }
		scenarioID  = func(s *Scenario) *string { return &s.ID }
		variableID  = func(v *Variable) *string { return &v.ID }
		locationID  = func(l *Location) *string { return &l.ID }
	)
	path := slices.Collect(p.Tokens())
	if len(path) == 1 {
		switch path[0] {
		case "characters":
			collect(sc, "character", st.Characters, characterID)
		case "worlds":
			collect(sc, "world", st.Worlds, worldID)
		case "scenarios":
			collect(sc, "scenario", st.Scenarios, scenarioID)
		default:
			return nil, false
		}
		sc.owner = true
		st.takeOwners(sc)
		for i := range st.Scenarios {
			take(sc, st.Scenarios[i].Cast, func(m *CastMember) *string { return &m.Seat })
		}
		return sc, true
	}

	if len(path) != 3 {
		return nil, false
	}
	i, ok := arrayIndex(path[1])
	var (
		entries []Entry
		vars    []Variable
		w       *World
		s       *Scenario
	)
	switch {
	case !ok:
		return nil, false
	case path[0] == "characters" && i < len(st.Characters):
		entries, vars = st.Characters[i].Entries, st.Characters[i].Variables
	case path[0] == "worlds" && i < len(st.Worlds):
		w = &st.Worlds[i]
		entries, vars = w.Entries, w.Variables
	case path[0] == "scenarios" && i < len(st.Scenarios):
		s = &st.Scenarios[i]
		entries, vars = s.Entries, s.Variables
	default:
		return nil, false
	}
	switch {
	case path[2] == "entries":
		entryID := func(e *Entry) *string { return &e.ID }
		collect(sc, "entry", entries, entryID)
		take(sc, entries, entryID)
	case path[2] == "variables":
		collect(sc, "variable", vars, variableID)
		take(sc, vars, variableID)
	case path[2] == "cast" && s != nil:
		seat := func(m *CastMember) *string { return &m.Seat }
		collect(sc, "seat", s.Cast, seat)
		take(sc, s.Cast, seat)
		st.takeOwners(sc)
		sc.owner = true
	case path[2] == "locations" && w != nil:
		collect(sc, "location", w.Locations, locationID)
		// Locations are unique in the story.
		for i := range st.Worlds {
			take(sc, st.Worlds[i].Locations, locationID)
		}
	case path[2] == "openings" && s != nil:
		openingID := func(o *Opening) *string { return &o.ID }
		collect(sc, "opening", s.Openings, openingID)
		take(sc, s.Openings, openingID)
	default:
		return nil, false
	}
	return sc, true
}

func (st *Story) takeOwners(sc *idScope) {
	take(sc, st.Characters, func(c *Character) *string { return &c.ID })
	take(sc, st.Worlds, func(w *World) *string { return &w.ID })
	take(sc, st.Scenarios, func(s *Scenario) *string { return &s.ID })
}

// collect sets the scope's kind and objects.
func collect[T any](sc *idScope, kind string, objects []T, id func(*T) *string) {
	sc.kind = kind
	for i := range objects {
		sc.objects = append(sc.objects, &objects[i])
		sc.ids = append(sc.ids, id(&objects[i]))
	}
}

// take adds the IDs of objects to those taken.
func take[T any](sc *idScope, objects []T, id func(*T) *string) {
	for i := range objects {
		p := id(&objects[i])
		sc.taken[*p] = append(sc.taken[*p], p)
	}
}

// check reports whether an object of the list can take the ID id.
func (sc *idScope) check(id string) error {
	switch {
	case !macro.IsAuthorID(id) || sc.owner && (slices.Contains(reservedOwnerIDs, id) || id == "you" && sc.kind != "seat"):
		return fmt.Errorf("troupe: %q: %w for a %s", id, ErrIDInvalid, sc.kind)
	case len(sc.taken[id]) > 0:
		return fmt.Errorf("troupe: %q: %w", id, ErrIDTaken)
	}
	return nil
}

// arrayIndex reads tok as an array index: 0, or digits that don't start with
// 0 (RFC 6901 section 4).
func arrayIndex(tok string) (int, bool) {
	if tok == "" || tok[0] == '0' && tok != "0" || strings.Trim(tok, "0123456789") != "" {
		return 0, false
	}
	i, err := strconv.Atoi(tok)
	return i, err == nil
}
