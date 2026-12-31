package troupe

import (
	"crypto/sha256"
	"encoding/binary"
	"math/rand/v2"
)

// Draws supplies live entry draws (Format 7.2, 9). Return the same result
// for the same opaque key across replies and retries. Use a Seed to do so
// without storing results.
type Draws interface {
	// Chance returns a percentage in [0, 100) for the entry reference.
	Chance(ref string, key [32]byte) float64
	// Random returns a zero-based option index out of n.
	Random(key [32]byte, n int) int
}

// Seed is a caller-chosen seed for one play. Workers using the same seed
// and revisions agree regardless of evaluation order.
type Seed [32]byte

func (s Seed) source(key [32]byte) *rand.Rand {
	seed := sha256.Sum256(append(s[:], key[:]...))
	return rand.New(rand.NewChaCha8(seed)) //nolint:gosec // Reproducible game draws.
}

// Chance returns the key's percentage in [0, 100).
func (s Seed) Chance(_ string, key [32]byte) float64 {
	return s.source(key).Float64() * 100
}

// Random returns the key's zero-based option index out of n.
func (s Seed) Random(key [32]byte, n int) int {
	return s.source(key).IntN(n)
}

func (pl *Play) revision(message, ref string) uint64 {
	if pl.Revision == nil {
		return 0
	}
	return pl.Revision(message, ref)
}

// Chain only round owners. Editing one changes later rounds on its paths,
// but a second player in the same turn leaves the chain alone (Format 7.2).
func (pl *Play) startRound(s *state, id string) {
	b := binary.LittleEndian.AppendUint64(s.roundKey[:], pl.revision(id, ""))
	s.roundKey = sha256.Sum256(append(b, id...))
}

// Occurrence zero is chance. Message IDs cannot contain a zero byte
// (Format 2.3), so a session addition and its reference stay distinct.
func (pl *Play) drawKey(s *state, ref, added string, occurrence uint64) [32]byte {
	b := binary.LittleEndian.AppendUint64(s.roundKey[:], occurrence)
	b = binary.LittleEndian.AppendUint64(b, pl.revision(added, ref))
	b = append(b, added...)
	b = append(b, 0)
	return sha256.Sum256(append(b, ref...))
}
