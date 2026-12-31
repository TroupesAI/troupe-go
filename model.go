package troupe

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"

	"github.com/TroupesAI/troupe-go/internal/ijson"
)

// Optional flags default to false (Format 2.2), but a save must distinguish
// an explicit false from an absent flag (Format 15.1).
func flag(b *bool) bool { return b != nil && *b }

// Story is a story (Format 3).
type Story struct {
	Schema   string   `json:"$schema,omitempty"`
	Troupe   string   `json:"troupe"`
	ID       string   `json:"id,omitempty"`
	Name     string   `json:"name,omitempty"`
	Tagline  string   `json:"tagline,omitempty"`
	Version  string   `json:"version,omitempty"`
	Authors  []string `json:"authors,omitempty"`
	About    string   `json:"about,omitempty"`
	Language string   `json:"language,omitempty"`
	Tags     []string `json:"tags,omitempty"`
	Rating   string   `json:"rating,omitempty"` // "general", "mature" or "explicit"; "" for unrated, which may be explicit
	// Warnings is nil when absent, which says nothing about the content, and
	// points to an empty list when no warning applies.
	Warnings   *[]string      `json:"warnings,omitzero"`
	Cover      string         `json:"cover,omitempty"`
	Characters []Character    `json:"characters,omitempty"`
	Worlds     []World        `json:"worlds,omitempty"`
	Scenarios  []Scenario     `json:"scenarios,omitempty"`
	Ext        jsontext.Value `json:"ext,omitzero"`
	Unknown    jsontext.Value `json:",embed"`
}

// Character is a character (Format 4).
type Character struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Aliases     []string       `json:"aliases,omitempty"`
	Description string         `json:"description"`
	Summary     string         `json:"summary,omitempty"`
	Examples    [][]Line       `json:"examples,omitempty"`
	Entries     []Entry        `json:"entries,omitempty"`
	Variables   []Variable     `json:"variables,omitempty"`
	Avatar      string         `json:"avatar,omitempty"`
	Images      []Image        `json:"images,omitempty"`
	Ext         jsontext.Value `json:"ext,omitzero"`
	Unknown     jsontext.Value `json:",embed"`
}

// Image is a tagged alternate portrait (Format 4).
type Image struct {
	Src     string         `json:"src"`
	Tags    []string       `json:"tags"`
	Unknown jsontext.Value `json:",embed"`
}

// Line is a line of a character's example exchange (Format 4).
type Line struct {
	Speaker string         `json:"speaker,omitempty"` // "char", "player" or a character ID; "" for narration
	Text    string         `json:"text"`
	Ext     jsontext.Value `json:"ext,omitzero"`
	Unknown jsontext.Value `json:",embed"`
}

// World is a world (Format 5).
type World struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Locations   []Location     `json:"locations,omitempty"`
	Entries     []Entry        `json:"entries,omitempty"`
	Variables   []Variable     `json:"variables,omitempty"`
	Ext         jsontext.Value `json:"ext,omitzero"`
	Unknown     jsontext.Value `json:",embed"`
}

// Location is a place in a world (Format 5).
type Location struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parent      string         `json:"parent,omitempty"`
	Image       string         `json:"image,omitempty"`
	Ext         jsontext.Value `json:"ext,omitzero"`
	Unknown     jsontext.Value `json:",embed"`
}

// Scenario is a scenario (Format 6).
type Scenario struct {
	ID           string       `json:"id"`
	Name         string       `json:"name,omitempty"`
	Tagline      string       `json:"tagline,omitempty"`
	Premise      string       `json:"premise,omitempty"`
	Briefing     string       `json:"briefing,omitempty"`
	Mode         string       `json:"mode,omitempty"`         // "characters" or "narrator"; "" for characters
	NarratorName string       `json:"narratorName,omitempty"` // "" for "the narrator"
	Cast         []CastMember `json:"cast,omitempty"`
	// Worlds is nil when absent, which means every story world, and points to
	// an empty list for none.
	Worlds    *[]string      `json:"worlds,omitzero"`
	Openings  []Opening      `json:"openings,omitempty"`
	Entries   []Entry        `json:"entries,omitempty"`
	Variables []Variable     `json:"variables,omitempty"`
	Ext       jsontext.Value `json:"ext,omitzero"`
	Unknown   jsontext.Value `json:",embed"`
}

// CastMember is a member of a scenario's cast (Format 6.1).
type CastMember struct {
	Character string         `json:"character,omitempty"`
	Seat      string         `json:"seat,omitempty"`
	Player    *bool          `json:"player,omitzero"`
	Notes     string         `json:"notes,omitempty"`
	Spoiler   *bool          `json:"spoiler,omitzero"`
	Ext       jsontext.Value `json:"ext,omitzero"`
	Unknown   jsontext.Value `json:",embed"`
}

// Opening is a way a scenario starts (Format 6.3).
type Opening struct {
	ID      string                    `json:"id"`
	Name    string                    `json:"name,omitempty"`
	Set     map[string]jsontext.Value `json:"set,omitempty"`
	Content []Part                    `json:"content,omitempty"`
	Ext     jsontext.Value            `json:"ext,omitzero"`
	Unknown jsontext.Value            `json:",embed"`
}

// The values an entry's fields take when it doesn't give them (Format 7).
const (
	DefaultChance   = 100
	DefaultPriority = 50
)

// Entry is an entry (Format 7).
type Entry struct {
	ID          string         `json:"id"`
	Text        string         `json:"text"`
	Title       string         `json:"title,omitempty"`
	Keywords    []string       `json:"keywords,omitempty"`
	Retrievable *bool          `json:"retrievable,omitzero"`
	When        string         `json:"when,omitempty"`
	Chance      *float64       `json:"chance,omitzero"`    // a percent, nil for DefaultChance
	Priority    *int           `json:"priority,omitzero"`  // nil for DefaultPriority
	Position    string         `json:"position,omitempty"` // "system" or "context"; "" for context, unless Depth is set
	Depth       *int64         `json:"depth,omitzero"`
	KnownBy     Audience       `json:"knownBy,omitempty"` // nil for the owner's default (Format 7.4)
	Disabled    *bool          `json:"disabled,omitzero"`
	Ext         jsontext.Value `json:"ext,omitzero"`
	Unknown     jsontext.Value `json:",embed"`
}

// Audience lists character or seat IDs and optionally "narrator" (Format 7.4).
// Audience{"everyone"} denotes the special audience "everyone".
type Audience []string

// MarshalJSON writes the special audience as a string.
func (a Audience) MarshalJSON() ([]byte, error) {
	if a.everyone() {
		return []byte(`"everyone"`), nil
	}
	return json.Marshal([]string(a))
}

// UnmarshalJSON reads an audience in either form.
func (a *Audience) UnmarshalJSON(data []byte) error {
	if jsontext.Value(data).Kind() == '"' {
		var id string
		if err := json.Unmarshal(data, &id); err != nil {
			return err
		}
		if id != "everyone" {
			return errors.New("troupe: invalid audience")
		}
		*a = Audience{id}
		return nil
	}
	return json.Unmarshal(data, (*[]string)(a))
}

// Variable is a variable's declaration (Format 8).
type Variable struct {
	ID          string                    `json:"id"`
	Name        string                    `json:"name,omitempty"`
	Type        string                    `json:"type"` // "bool", "int", "string", "character", "enum" or "set"
	Values      []string                  `json:"values,omitempty"`
	Labels      map[string]string         `json:"labels,omitempty"` // display names by value; a bool's by "true" and "false"
	Min         *int64                    `json:"min,omitzero"`
	Max         *int64                    `json:"max,omitzero"`
	Initial     jsontext.Value            `json:"initial,omitzero"` // nil for the type's default
	Per         string                    `json:"per,omitempty"`    // "cast" or "*"
	InitialFor  map[string]jsontext.Value `json:"initialFor,omitempty"`
	Description string                    `json:"description"`
	By          []string                  `json:"by,omitzero"` // nil for ["model"], empty for openings only
	MaxStep     int64                     `json:"maxStep,omitzero"`
	OneWay      *bool                     `json:"oneWay,omitzero"`
	Spoiler     *bool                     `json:"spoiler,omitzero"`
	Ext         jsontext.Value            `json:"ext,omitzero"`
	Unknown     jsontext.Value            `json:",embed"`
}

// Session is a session: its header line, then its messages (Format 11).
type Session struct {
	Header   SessionHeader
	Messages []Message // in line order
}

// Head returns the ID of the last message on s's current path (Format 11):
// its header's head, else its last message line's, or "" when it has none.
func (s *Session) Head() string {
	if s.Header.Head == "" && len(s.Messages) > 0 {
		return s.Messages[len(s.Messages)-1].ID
	}
	return s.Header.Head
}

// SessionHeader is the first line of a session (Format 11).
type SessionHeader struct {
	Schema     string         `json:"$schema,omitempty"`
	Troupe     string         `json:"troupe"`
	ID         string         `json:"id"`
	Name       string         `json:"name,omitempty"`
	Story      StoryRef       `json:"story,omitzero"`
	Scenario   string         `json:"scenario"`
	Note       string         `json:"note,omitempty"`
	Characters []Character    `json:"characters,omitempty"`
	Worlds     []World        `json:"worlds,omitempty"`
	Head       string         `json:"head,omitempty"` // "" for the last message line (Session.Head)
	Ext        jsontext.Value `json:"ext,omitzero"`
	Unknown    jsontext.Value `json:",embed"`
}

// StoryRef identifies the story a session was last played with (Format 11.6).
type StoryRef struct {
	ID      string         `json:"id,omitempty"`
	Name    string         `json:"name,omitempty"`
	Version string         `json:"version,omitempty"`
	Unknown jsontext.Value `json:",embed"`
}

// Message is a line of a session after its header (Format 11).
type Message struct {
	ID      string                    `json:"id"`
	Parent  string                    `json:"parent,omitempty"`
	Opening string                    `json:"opening,omitempty"`
	From    string                    `json:"from"` // "player", "model" or "system"
	Char    string                    `json:"char,omitempty"`
	Content []Part                    `json:"content,omitempty"`
	At      string                    `json:"at,omitempty"` // RFC 3339, with its offset as written
	Set     map[string]jsontext.Value `json:"set,omitempty"`
	Drop    []string                  `json:"drop,omitempty"`
	Entries []Entry                   `json:"entries,omitempty"`
	Hidden  *bool                     `json:"hidden,omitzero"`
	Ext     jsontext.Value            `json:"ext,omitzero"`
	Unknown jsontext.Value            `json:",embed"`
}

// Part is a part of a message or an opening's content (Format 11). Src and
// Alt are set only for a media part, and Text only for a text part.
type Part struct {
	Type    string         `json:"type,omitempty"` // "" or "text" for text, otherwise "image", "audio" or "video"
	Text    string         `json:"text"`
	Src     string         `json:"src,omitempty"`
	Alt     string         `json:"alt,omitempty"`
	Speaker string         `json:"speaker,omitempty"` // defaults to the message's Char
	KnownBy Audience       `json:"knownBy,omitempty"` // nil for the witness rule (Format 11.5)
	Ext     jsontext.Value `json:"ext,omitzero"`
	Unknown jsontext.Value `json:",embed"`
}

// MarshalJSON writes st as a story document, its kind included, with the
// members of maps such as an opening's set sorted, so the same story always
// gives the same bytes.
func (st Story) MarshalJSON() ([]byte, error) {
	return st.marshalJSON(Version)
}

func (st Story) marshalJSON(version string) ([]byte, error) {
	st.Troupe = writeVersion(st.Troupe, version)
	type fields Story
	data, err := json.Marshal(struct {
		Kind string `json:"kind"`
		fields
	}{"story", fields(st)}, json.Deterministic(true), jsontext.AllowDuplicateNames(true))
	if err != nil || len(data) > maxStorySize {
		return nil, errors.New("troupe: cannot encode story")
	}
	// Check duplicate names once, along with raw numbers before
	// rounding to double (Format 2.2).
	floats, invalid := ijson.Check(data)
	if invalid != nil {
		return nil, errors.New("troupe: invalid story encoding")
	}
	value := jsontext.Value(data)
	if floats {
		if err := value.Format(jsontext.CanonicalizeRawFloats(true), jsontext.AllowDuplicateNames(true)); err != nil || len(value) > maxStorySize {
			return nil, errors.New("troupe: invalid story encoding")
		}
	}
	return value, nil
}

// MarshalJSON writes h as a session's header line, its kind included, with
// the members of maps sorted, as Story.MarshalJSON does.
func (h SessionHeader) MarshalJSON() ([]byte, error) {
	type fields SessionHeader
	return json.Marshal(struct {
		Kind string `json:"kind"`
		fields
	}{"session", fields(h)}, json.Deterministic(true))
}

// MarshalJSON writes p with the fields its type has: text for a text part,
// and src and alt for a media part.
func (p Part) MarshalJSON() ([]byte, error) {
	return json.Marshal(&p)
}

// MarshalJSONTo writes a part directly to enc so large openings need
// no intermediate encoding for each part.
func (p *Part) MarshalJSONTo(enc *jsontext.Encoder) error {
	if p.Type == "" || p.Type == "text" {
		return json.MarshalEncode(enc, (*partFields)(p))
	}
	return json.MarshalEncode(enc, struct {
		*partFields
		Text string `json:"text,omitzero"`
	}{partFields: (*partFields)(p)})
}

// UnmarshalJSONFrom reads the fields of a story apart from its fixed kind.
func (v *Story) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	type fields Story
	return json.UnmarshalDecode(dec, &struct {
		Kind string `json:"kind"`
		*fields
	}{fields: (*fields)(v)}, dec.Options())
}

// UnmarshalJSONFrom reads the fields of a session header apart from its fixed kind.
func (v *SessionHeader) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	type fields SessionHeader
	return json.UnmarshalDecode(dec, &struct {
		Kind string `json:"kind"`
		*fields
	}{fields: (*fields)(v)}, dec.Options())
}
