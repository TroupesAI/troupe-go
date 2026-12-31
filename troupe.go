// Package troupe reads and checks Troupe stories, sessions and packages,
// and computes what they mean.
//
// ReadStory, ReadSession, ReadPackage and Package.ReadSession report each
// independent failure, up to 1,000 in a document. A story with diagnostics
// can still be edited with Story.CheckID and Story.RenameID, but has no
// defined play. The typed model leaves absent fields at their zero values and
// retains extension data and unknown fields as JSON (Format 15.1).
//
// NewPlay plays a session with or without its story. NewScenarioPlay
// selects a scenario on its own. Play.Root resolves an opening, Play.StateAt
// replays a path and Play.Apply advances a state by one message. Play.PointAt
// builds the context for evaluating conditions and activating entries for
// one recipient. Use one Seed across replies and retries in a play.
//
// WriteSession writes a session from its typed model. PackageWriter assembles
// the root documents and other files into a package. Callers supply all
// streams and randomness. Plays, states and points can be shared by concurrent
// readers when the underlying documents are left unchanged.
package troupe

// Version is the Troupe version this module reads.
const Version = "0.16"
