package troupe

import (
	"cmp"
	"iter"
	"slices"
)

// Draws remembers the draws of one play across replies, retries and
// branches (Format 7.2). Reuse it while message and entry IDs keep their
// meaning. After an edit give changed messages and their descendants new
// IDs, or call Forget for the affected rounds and entries.
//
// Supply each function before the first call that needs it. Draws, like
// a random source, is for one goroutine at a time.
type Draws struct {
	// Chance draws a percentage in [0, 100) for the given entry reference.
	Chance func(ref string) float64
	// Random chooses a zero-based option index out of n.
	Random func(n int) int

	chances map[drawKey]float64
	choices map[drawKey][]int
}

type drawKey struct {
	round string // first player message with content, or the root
	ref   string
	added string // message that added a session entry
}

// Forget discards results for a changed entry reference or a round's
// initial message ID. After editing a round's initial message also forget
// subsequent rounds on affected paths (Format 7.2).
func (d *Draws) Forget(id string) {
	for k := range d.chances {
		if k.round == id || k.ref == id {
			delete(d.chances, k)
		}
	}
	for k := range d.choices {
		if k.round == id || k.ref == id {
			delete(d.choices, k)
		}
	}
}

func (d *Draws) passes(p *Point, a ActiveEntry) bool {
	if a.Entry.Chance == nil || *a.Entry.Chance == 100 {
		return true
	}
	key := drawKey{round: p.state.roundID, ref: a.Ref()}
	if a.Owner == "session" {
		key.added = p.entryAt[a.Entry.ID]
	}
	if d.chances == nil {
		d.chances = map[drawKey]float64{}
	}
	percent, ok := d.chances[key]
	if !ok {
		percent = d.Chance(key.ref)
		d.chances[key] = percent
	}
	return percent < *a.Entry.Chance
}

// ActiveEntry is an entry active for a reply, or one retrieval can activate.
type ActiveEntry struct {
	// Owner is the qualified owner of the entry, such as "characters/kai",
	// "worlds/veyra", "scenarios/heist" or "session".
	Owner string
	Entry Entry
}

// Ref returns the entry's reference (Format 2.4).
func (a ActiveEntry) Ref() string {
	return a.Owner + "/" + a.Entry.ID
}

// Priority returns the entry's priority, DefaultPriority when it has none.
func (a ActiveEntry) Priority() int {
	if a.Entry.Priority == nil {
		return DefaultPriority
	}
	return *a.Entry.Priority
}

// Position returns the entry's position, "context" when it has none, or ""
// when its depth places it inside the history instead (Format 7.3).
func (a ActiveEntry) Position() string {
	if a.Entry.Depth != nil {
		return ""
	}
	return cmp.Or(a.Entry.Position, "context")
}

// Applicable yields the entries that apply at p, each with its qualified
// owner (Format 7.1). It visits the scenario, worlds in use, characters in
// cast order and session entries in order of last addition. This includes
// disabled entries and entries unknown to the recipient.
func (p *Point) Applicable() iter.Seq2[string, Entry] {
	return func(yield func(string, Entry) bool) {
		add := func(owner string, entries []Entry) bool {
			for _, e := range entries {
				if !p.state.dropped[owner+"/"+e.ID] && !yield(owner, e) {
					return false
				}
			}
			return true
		}
		sc := p.play.scope
		if !add("scenarios/"+sc.scenario.ID, sc.scenario.Entries) {
			return
		}
		for _, id := range sc.worldIDs {
			if !add("worlds/"+id, sc.worlds[id].Entries) {
				return
			}
		}
		for _, id := range p.state.cast {
			if !add("characters/"+id, sc.all.characters[id].Entries) {
				return
			}
		}
		add("session", p.entries)
	}
}

// Active returns the entries active for the reply, in Applicable's order
// (Format 7.2). retrieved gives the references retrieved by the app. draws
// supplies the chance results for percentages strictly between 0 and 100.
func (p *Point) Active(retrieved []string, draws *Draws) []ActiveEntry {
	wanted := index(retrieved)
	var out []ActiveEntry
	hit := p.matcher()
	for a := range p.candidates(hit) {
		e := a.Entry
		_, found := wanted[a.Ref()]
		retrievable := flag(e.Retrievable)
		if (len(e.Keywords) > 0 || retrievable) && (!found || !retrievable) && !slices.ContainsFunc(e.Keywords, hit) {
			continue
		}
		if draws.passes(p, a) {
			out = append(out, a)
		}
	}
	return out
}

// Retrievable returns entries retrieval could activate that keywords
// haven't already triggered. Active checks chance once retrieved.
func (p *Point) Retrievable() []ActiveEntry {
	var out []ActiveEntry
	hit := p.matcher()
	for a := range p.candidates(hit) {
		if flag(a.Entry.Retrievable) && !slices.ContainsFunc(a.Entry.Keywords, hit) {
			out = append(out, a)
		}
	}
	return out
}

func (p *Point) candidates(hit func(string) bool) iter.Seq[ActiveEntry] {
	return func(yield func(ActiveEntry) bool) {
		for owner, e := range p.Applicable() {
			if flag(e.Disabled) || e.Chance != nil && *e.Chance == 0 || !p.State().KnowsEntry(p.char, owner, &e) {
				continue
			}
			if e.When != "" {
				// A condition lost to a revision is false as a whole (Format 11.6).
				if ok, _ := p.eval(e.When, owner, hit); !ok {
					continue
				}
			}
			if !yield(ActiveEntry{Owner: owner, Entry: e}) {
				return
			}
		}
	}
}
