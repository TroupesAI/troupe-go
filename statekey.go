package troupe

import "iter"

// StateKey is a state key and the declaration it writes (Format 8.5).
type StateKey struct {
	Name     string    // full state key, such as "state.trust.kai"
	Key      string    // character or seat ID for a "cast" variable, otherwise ""
	Variable *Variable // nil for the scene
	Owner    string    // ID of the variable's owner, "" for the scene
}

// StateKeys yields keys an opening can write, including the variables of
// characters and worlds outside the scenario, and "cast" keys for seats
// from any scenario (Format 8.5, 15.3). For keys in use at a message,
// see State.All.
func (pl *Play) StateKeys() iter.Seq[StateKey] {
	return func(yield func(StateKey) bool) {
		if !yield(StateKey{Name: "scene.location"}) || !yield(StateKey{Name: "scene.present"}) {
			return
		}
		for _, b := range pl.scope.bindings {
			if !b.keys(pl.scope.openingCast, yield) {
				return
			}
		}
	}
}

func (b *binding) keys(cast []string, yield func(StateKey) bool) bool {
	k := StateKey{Name: b.name, Variable: b.v, Owner: b.owner}
	if b.v.Per != "cast" {
		return yield(k)
	}
	for _, id := range cast {
		k.Key = id
		k.Name = b.name + "." + id
		if !yield(k) {
			return false
		}
	}
	return true
}
