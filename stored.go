package troupe

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"strings"
)

// State storage is private to this library. A later revision that needs
// another field to resume replay must reject states that lack it.
type stored struct {
	Troupe       string                    `json:"troupe"`
	Values       map[string]jsontext.Value `json:"values"`
	Location     string                    `json:"location"`
	Present      []string                  `json:"present"`
	Players      []string                  `json:"players"`
	Cast         []string                  `json:"cast"`
	Appeared     map[string]bool           `json:"appeared,omitempty"`
	Opening      string                    `json:"opening,omitempty"`
	Round        int                       `json:"round,omitzero"`
	RoundKey     []byte                    `json:"roundKey"`
	Replied      bool                      `json:"replied,omitzero"`
	LastAt       string                    `json:"lastAt,omitempty"`
	BeforeTurnAt string                    `json:"beforeTurnAt,omitempty"`
	TurnAt       string                    `json:"turnAt,omitempty"`
	PlayerAt     string                    `json:"playerAt,omitempty"`
	Player       string                    `json:"player,omitempty"`
	Spoken       map[string]int            `json:"spoken,omitempty"`
	Speeches     int                       `json:"speeches,omitzero"`
	Entries      []Entry                   `json:"entries,omitempty"`
	EntryAt      map[string]string         `json:"entryAt,omitempty"`
	Dropped      map[string]bool           `json:"dropped,omitempty"`
}

// ErrStateFormat is wrapped by UnmarshalState for an incompatible stored
// format. Replay the path to compute the state again.
var ErrStateFormat = errors.New("the stored state is in a format this release doesn't read")

// MarshalJSON returns s as JSON for Play.UnmarshalState, including pending
// writes to keys outside the cast, the current entries and the turn history
// needed to continue replay. No string holds U+0000, so a database type such
// as PostgreSQL's jsonb can hold it. The zero State cannot be stored.
func (s State) MarshalJSON() ([]byte, error) {
	if s.s == nil {
		return nil, errors.New("troupe: the zero State holds nothing to store")
	}
	a := s.s
	v := stored{
		Troupe: Version, Values: make(map[string]jsontext.Value, len(a.values)),
		Location: a.location, Present: a.present, Players: a.players, Cast: a.cast, Appeared: a.appeared,
		Opening: a.opening, Round: a.round, RoundKey: a.roundKey[:], Replied: a.replied,
		LastAt: a.lastAt, BeforeTurnAt: a.beforeTurnAt, TurnAt: a.turnAt, PlayerAt: a.playerAt,
		Player: a.player, Spoken: a.spoken, Speeches: a.speeches,
		Dropped: a.dropped,
	}
	v.Entries, v.EntryAt = a.sessionEntries()
	for key, x := range a.values {
		raw, err := json.Marshal(x, json.Deterministic(true))
		if err != nil {
			return nil, err
		}
		v.Values[key] = raw
	}
	data, err := json.Marshal(v, json.Deterministic(true))
	if err != nil {
		return nil, err
	}
	if !bytes.Contains(data, []byte(`\u000`)) {
		return data, nil
	}
	return mapStrings(data, hideNUL.Replace)
}

// UnmarshalState restores JSON from State.MarshalJSON for the same story and
// header. After changes to either, replay the messages instead. It wraps
// ErrStateFormat for an incompatible storage format.
func (pl *Play) UnmarshalState(data []byte) (State, error) {
	if bytes.Contains(data, []byte(`\u0001`)) {
		var err error
		if data, err = mapStrings(data, showNUL.Replace); err != nil {
			return State{}, errors.New("troupe: the stored state isn't JSON")
		}
	}
	var v stored
	if json.Unmarshal(data, &v) != nil {
		return State{}, errors.New("troupe: the stored state isn't one State.MarshalJSON writes")
	}
	if v.Troupe != Version {
		return State{}, fmt.Errorf("troupe: %w: it is of another Troupe version", ErrStateFormat)
	}
	if len(v.RoundKey) != 32 {
		return State{}, fmt.Errorf("troupe: %w: missing round key", ErrStateFormat)
	}
	if v.Values == nil || v.Cast == nil || v.Present == nil || v.Players == nil {
		return State{}, errors.New("troupe: incomplete stored state")
	}
	s := &state{
		values: make(map[string]any, len(v.Values)), joined: map[string]bool{},
		location: v.Location, present: v.Present, players: v.Players, cast: v.Cast, appeared: v.Appeared,
		opening: v.Opening, round: v.Round, roundKey: [32]byte(v.RoundKey), replied: v.Replied,
		lastAt: v.LastAt, beforeTurnAt: v.BeforeTurnAt, turnAt: v.TurnAt, playerAt: v.PlayerAt,
		player: v.Player, spoken: v.Spoken, speeches: v.Speeches,
		dropped: v.Dropped,
	}
	for _, id := range s.cast {
		if pl.scope.all.characters[id] == nil {
			return State{}, errors.New("troupe: unknown stored cast member")
		}
		s.joined[id] = true
	}
	for i := range v.Entries {
		source, ok := v.EntryAt[v.Entries[i].ID]
		if !ok {
			return State{}, errors.New("troupe: missing entry source")
		}
		s.entries = &entryBatch{before: s.entries, message: source, add: v.Entries[i : i+1]}
	}
	for key, raw := range v.Values {
		b, _, ok := pl.scope.openingVariable(key)
		if !ok {
			return State{}, errors.New("troupe: unknown stored state key")
		}
		if s.values[key], ok = decodeValue(b.v, b.values, raw, false); !ok {
			return State{}, errors.New("troupe: incompatible stored state value")
		}
	}
	return State{pl.scope, s}, nil
}

// A stored state writes U+0000 as U+0001 0, and U+0001 as U+0001 U+0001.
var (
	hideNUL = strings.NewReplacer("\x01", "\x01\x01", "\x00", "\x010")
	showNUL = strings.NewReplacer("\x01\x01", "\x01", "\x010", "\x00")
)

// mapStrings returns the JSON value data with f applied to each of its
// strings, member names included.
func mapStrings(data []byte, f func(string) string) ([]byte, error) {
	dec := jsontext.NewDecoder(bytes.NewReader(data))
	var out bytes.Buffer
	enc := jsontext.NewEncoder(&out)
	for {
		tok, err := dec.ReadToken()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if tok.Kind() == '"' {
			tok = jsontext.String(f(tok.String()))
		}
		if err := enc.WriteToken(tok); err != nil {
			return nil, err
		}
	}
	return bytes.TrimSuffix(out.Bytes(), []byte("\n")), nil
}
