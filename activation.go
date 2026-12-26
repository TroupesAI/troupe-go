package troupe

import (
	"cmp"
	"iter"
	"math/rand/v2"
	"slices"
)

// ActiveEntry is an entry active for the message being written, or one whose
// retrieval would activate it (Format 7.2).
type ActiveEntry struct {
	// Owner is the entry's owner: a character, world or scenario ID, or
	// "session" for a session entry. Render and Eval take it as the owner.
	Owner string
	Entry Entry
	// Kept reports whether the entry's sticky keeps it active from a message
	// that records it, so the message being written doesn't record it in
	// activated again (Format 11.4).
	Kept bool
}

// Ref returns the entry's reference: its owner, "/" and its ID (Format 2.4).
func (a *ActiveEntry) Ref() string {
	return a.Owner + "/" + a.Entry.ID
}

// Priority returns the entry's priority, DefaultPriority when it has none.
func (a *ActiveEntry) Priority() int {
	if a.Entry.Priority == nil {
		return DefaultPriority
	}
	return *a.Entry.Priority
}

// Position returns the entry's position, "context" when it has none, or ""
// when its depth places it inside the history instead (Format 7.3).
func (a *ActiveEntry) Position() string {
	if a.Entry.Depth != nil {
		return ""
	}
	return cmp.Or(a.Entry.Position, "context")
}

// group names the entry's group among every owner's.
func (a *ActiveEntry) group() string {
	return a.Owner + "/" + a.Entry.Group
}

// Applicable yields each entry that applies to the message being written
// at p, paired with its owner's ID (Format 6.4, 7.1). It visits the scenario,
// the worlds in use, the cast characters present or being written for, then
// "session" for the current entries on this path (Format 11.3). Each owner's
// entries keep their order.
//
// This includes disabled entries and entries unknown to whoever the message
// is for. See Play.KnowsEntry and Active.
func (p *Point) Applicable() iter.Seq2[string, Entry] {
	return func(yield func(string, Entry) bool) {
		add := func(owner string, entries []Entry) bool {
			for _, e := range entries {
				if !yield(owner, e) {
					return false
				}
			}
			return true
		}
		sc := p.play.scope
		if !add(sc.scenario.ID, sc.scenario.Entries) {
			return
		}
		for _, id := range sc.worldIDs {
			if !add(id, sc.worlds[id].Entries) {
				return
			}
		}
		// scene.present is in cast order (Format 8.6). Searching it for
		// each character would be quadratic in the default cast (Format 6.1).
		present := p.state.present
		for _, id := range sc.cast {
			if len(present) > 0 && present[0] == id {
				present = present[1:]
			} else if id != p.char {
				continue
			}
			if c := sc.characters[id]; c != nil && !add(id, c.Entries) {
				return
			}
		}
		add("session", p.state.entries)
	}
}

// Active returns the entries active for the message being written at p
// (Format 7.2), in Applicable's order. Only entries that apply, aren't
// disabled and are known to whoever the message is for can activate.
//
// An entry with keywords activates when one matches its scanned text, a
// retrievable one when retrieved names its reference, one with both by either,
// and one with neither always, while its when holds. retrieved holds the Ref
// of each entry the caller retrieved, of those Retrievable gives; any other
// reference changes nothing. The rounds of the messages that record an entry
// in activated time it: sticky keeps it active, and once and cooldown keep it
// from activating again. Of the entries that would activate, group keeps one
// of each owner's group, of the highest priority, chosen by weight among
// equals, where an entry sticky keeps wins against equals that aren't kept,
// and then chance lets each through, so a chosen entry that fails it leaves
// its group empty. r draws for weight and chance, so activation is
// reproducible from the caller's source.
//
// Which active entries reach the model is the caller's to choose, by their
// Priority, and where each goes by its Position, or by Entry.Depth (Format
// 7.3). The message being written records the Ref of those that reach it in
// activated, apart from those Kept; one whose text renders as nothing or only
// whitespace reaches nothing (Format 11.4).
func (p *Point) Active(retrieved []string, r *rand.Rand) []ActiveEntry {
	wanted := make(map[string]bool, len(retrieved))
	for _, ref := range retrieved {
		wanted[ref] = true
	}
	var active []ActiveEntry
	for a := range p.candidates() {
		if p.activates(&a, wanted[a.Ref()]) {
			active = append(active, a)
		}
	}
	return slices.DeleteFunc(compete(active, r), func(a ActiveEntry) bool {
		c := a.Entry.Chance
		return !a.Kept && c != nil && *c < 100 && r.IntN(100) >= *c
	})
}

// Retrievable returns the retrievable entries that retrieving would activate
// at p, in Active's order: those that activate when retrieved and not
// otherwise, and that can win their group, since no entry of it active without
// retrieval has a higher priority, or an equal one and is kept (Format 7.2).
// chance is drawn only once they are retrieved. The caller retrieves those
// that are relevant, by their title or text, and passes each one's Ref to
// Active.
func (p *Point) Retrievable() []ActiveEntry {
	var out []ActiveEntry
	top := map[string]int{} // the highest rank of each group's entries active without retrieval
	for a := range p.candidates() {
		switch {
		case p.activates(&a, false):
			if a.Entry.Group != "" {
				top[a.group()] = max(top[a.group()], rank(&a))
			}
		case a.Entry.Retrievable && p.activates(&a, true):
			out = append(out, a)
		}
	}
	return slices.DeleteFunc(out, func(a ActiveEntry) bool {
		return a.Entry.Group != "" && top[a.group()] > rank(&a)
	})
}

// Even an entry kept by sticky must still apply and be known (Format 7.2).
func (p *Point) candidates() iter.Seq[ActiveEntry] {
	return func(yield func(ActiveEntry) bool) {
		for owner, e := range p.Applicable() {
			if e.Disabled || !p.play.KnowsEntry(p.char, &e) {
				continue
			}
			if !yield(ActiveEntry{Owner: owner, Entry: e}) {
				return
			}
		}
	}
}

// activates reports whether a candidate activates at p, retrieved or not,
// before its group competes and its chance is drawn, and sets whether it is
// kept (Format 7.2).
func (p *Point) activates(a *ActiveEntry, retrieved bool) bool {
	e := &a.Entry
	// An entry recorded at a message of round t with sticky s stays active
	// through round t + s, and with cooldown c can't activate again through
	// round t + s + c.
	if t, ok := p.state.activated[a.Ref()]; ok {
		round, end := int64(p.state.round), int64(t)+e.Sticky
		switch {
		case e.Sticky > 0 && round <= end:
			a.Kept = true
			return true
		case e.Once, e.Cooldown > 0 && round <= end+e.Cooldown:
			return false
		}
	}
	depth := DefaultScanDepth
	if e.ScanDepth != nil {
		depth = *e.ScanDepth
	}
	switch {
	case e.Retrievable && retrieved:
	case slices.ContainsFunc(e.Keywords, func(k string) bool { return p.hit(k, depth) }):
	case len(e.Keywords) > 0 || e.Retrievable:
		return false
	}
	if e.When != "" {
		if ok, err := p.Eval(e.When, a.Owner, depth); err != nil || !ok {
			return false
		}
	}
	return true
}

// compete keeps, of the active entries of each owner's group, one of the
// highest priority, chosen by weight among equals, where an entry sticky keeps
// wins against equals that aren't kept (Format 7.2).
func compete(active []ActiveEntry, r *rand.Rand) []ActiveEntry {
	groups := map[string][]int{} // each group's entries, by owner and group
	var order []string           // the groups, in the order of their first entries
	for i, a := range active {
		if a.Entry.Group == "" {
			continue
		}
		g := a.group()
		if groups[g] == nil {
			order = append(order, g)
		}
		groups[g] = append(groups[g], i)
	}
	lose := make([]bool, len(active))
	for _, g := range order {
		members := groups[g]
		top := 0
		for _, i := range members {
			top = max(top, rank(&active[i]))
		}
		var best []int
		for _, i := range members {
			if rank(&active[i]) == top {
				best = append(best, i)
			}
		}
		var total int64
		for _, i := range best {
			total += weight(&active[i].Entry)
		}
		winner := best[0]
		if len(best) > 1 {
			n := r.Int64N(total)
			for _, i := range best {
				if n -= weight(&active[i].Entry); n < 0 {
					winner = i
					break
				}
			}
		}
		for _, i := range members {
			lose[i] = i != winner
		}
	}
	var out []ActiveEntry
	for i, a := range active {
		if !lose[i] {
			out = append(out, a)
		}
	}
	return out
}

// rank orders the entries of a group before weight chooses among equals: by
// priority, and an entry kept above one that isn't.
func rank(a *ActiveEntry) int {
	r := 2 * a.Priority()
	if a.Kept {
		r++
	}
	return r
}

// weight returns e's weight, DefaultWeight when it has none or, in a document
// that doesn't conform, one below 1, so a group's total stays positive for
// Int64N.
func weight(e *Entry) int64 {
	return int64(max(e.Weight, DefaultWeight))
}
