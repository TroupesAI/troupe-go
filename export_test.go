package troupe

// ReadStoryAs, ReadSessionAs and ReadPackageAs exercise Format 13 from
// 1.0 with this draft's fields and rules (conformance README section 3.6).
var (
	ReadStoryAs    = readStoryAs
	ReadSessionAs  = readSessionAs
	ReadPackageAs  = readPackageAs
	WriteSessionAs = writeSessionAs
)

// WriteStoryAs saves a story at the version under test.
func WriteStoryAs(st *Story, version string) ([]byte, error) {
	return st.marshalJSON(version)
}
