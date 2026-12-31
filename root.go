package troupe

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"maps"
	"slices"
	"unicode/utf8"
)

// Root makes a system root for opening, or a start without one when opening
// is empty (Format 11.1). A change to scene.players replaces players from
// the start. Root applies the opening, player choices for variables whose
// By includes "player", then the remaining changes. draw chooses
// a zero-based option for each random macro in the retained parts.
//
// It returns no message on an unknown opening, invalid choice or overflow.
// The caller supplies the ID and timestamp before writing the session.
func (pl *Play) Root(opening string, players []string, choices, changes map[string]jsontext.Value, draw func(int) int) (Message, error) {
	sc := pl.scope
	var o Opening
	if opening != "" {
		i := slices.IndexFunc(sc.scenario.Openings, func(o Opening) bool { return o.ID == opening })
		if i < 0 {
			return Message{}, errors.New("troupe: the scenario has no opening " + opening)
		}
		o = sc.scenario.Openings[i]
	}

	invalidPlayers := errors.New("troupe: invalid starting players")
	if raw, ok := changes["scene.players"]; ok {
		players = nil
		if raw.Kind() != '[' || json.Unmarshal(raw, &players) != nil {
			return Message{}, invalidPlayers
		}
	}
	if len(players) > 1000 || len(index(players)) != len(players) {
		return Message{}, invalidPlayers
	}
	start := pl.initial.clone()
	start.join(sc, players, true, &ownership{})
	var present []string
	if raw := o.Set["scene.present"]; raw != nil {
		if json.Unmarshal(raw, &present) != nil {
			return Message{}, errors.New("troupe: invalid opening presence")
		}
		present = slices.DeleteFunc(present, func(id string) bool { return start.vacant(sc, id) })
		for _, id := range players {
			if !flag(sc.member(id).Spoiler) && !slices.Contains(present, id) {
				present = append(present, id)
			}
		}
	} else {
		for _, id := range start.cast {
			if !flag(sc.member(id).Spoiler) {
				present = append(present, id)
			}
		}
	}
	root := Message{Opening: opening, From: "system", Set: map[string]jsontext.Value{"scene.location": jsontext.Value(`""`)}}
	maps.Copy(root.Set, o.Set)
	for key, ids := range map[string][]string{"scene.players": players, "scene.present": present} {
		raw, err := json.Marshal(ids)
		if err != nil {
			return Message{}, errors.New("troupe: invalid starting scene")
		}
		root.Set[key] = raw
	}
	invalidChoice := errors.New("troupe: invalid starting choice")
	for key, raw := range choices {
		b, _, ok := sc.openingVariable(key)
		if !ok || !slices.Contains(b.v.By, "player") {
			return Message{}, invalidChoice
		}
		if _, ok := value(b.v, b.values, raw); !ok {
			return Message{}, invalidChoice
		}
		root.Set[key] = raw
	}
	maps.Copy(root.Set, changes)
	at := pl.Apply(pl.Initial(), &root)

	// Bound the entire line as parts expand, before retaining more than
	// the line can hold. Its ID needs at least one byte (Format 2.3, 9, 14).
	data, err := json.Marshal(root, jsontext.CanonicalizeRawFloats(true))
	if err != nil || len(data) >= maxStorySize || len(at.s.present) > 1000 {
		return Message{}, errors.New("troupe: invalid root set")
	}
	size := len(data)
	for _, part := range o.Content {
		if at.s.vacant(sc, part.Speaker) {
			continue
		}
		c := renderContext{at, "scenarios/" + sc.scenario.ID, root.Speaker(&part)}
		text := &part.Text
		if part.Src != "" {
			text = &part.Alt
		}
		var ok bool
		*text, ok = c.render(*text, draw, true)
		if !ok || utf8.RuneCountInString(*text) > maxPartText {
			return Message{}, errors.New("troupe: opening exceeds the text limit")
		}
		if len(root.Content) == 0 {
			size += len(`,"content":[]`)
		} else {
			size++
		}
		data, err := json.Marshal(part, jsontext.CanonicalizeRawFloats(true))
		size += len(data)
		if err != nil || size >= maxStorySize {
			return Message{}, errors.New("troupe: opening exceeds the line limit")
		}
		root.Content = append(root.Content, part)
	}
	return root, nil
}

func (s *state) vacant(sc *scope, id string) bool {
	return !s.joined[id] && (sc.openingKeys[id] || flag(sc.member(id).Player))
}
