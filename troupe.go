// Package troupe reads files in the Troupe format, checks them, and computes
// what they mean, as the Troupe specification defines.
//
// ReadStory, ReadSession and ReadPackage read the three forms of a file,
// Package.ReadSessions reads a package's sessions, and Check runs the checks
// reading leaves. A document with any diagnostic doesn't conform, and serves
// only to report them. Package.Open streams a package's other files, such as
// its images, and ReadPackageStory and ReadPackageSession read its story.json
// and its sessions stored apart from it. Session.Head gives the ID of the last
// message on a session's current path.
// Story.FileFields and Session.FileFields yield the fields that hold a file,
// and ReplaceFileFields and ReplaceSessionFileFields set or remove them in a
// story's JSON or a session's lines, keeping every other byte. PackageWriter
// writes a package.
//
// For an editor, Story.CheckID checks the ID of an object being added, and
// Story.RenameID makes the JSON Patch that renames one with every reference
// to it.
//
// NewPlay makes the play of a session: a story's scenario as the session plays
// it. NewScenarioPlay makes a scenario's play on its own. A play gives its
// cast, the worlds in use, its mode, what it calls the narrator, the state
// keys its changes can write, and its states: Initial, StateAt for a message,
// and Apply, which gives a message's state from its parent's, so a caller that
// keeps each message's state never replays a path. CheckChanges judges a
// message's changes before they are recorded. A State marshals to JSON, and
// UnmarshalState restores it. From a message's parent's state, KnownBy tells
// who knows each of its parts and RenderParts shows them. KnowsEntry reports
// whether a character or the narrator knows an entry. Render resolves the
// macros in author text, and PointAt builds the point where the next message
// is written. There Point.Eval evaluates conditions, Point.Applicable yields
// the entries that apply and Point.Active gives those that activate. Root
// makes the root a session starts with from an opening, and Escape writes a
// player's or a model's words where macros resolve.
//
// The typed model mirrors documents as written (Format 2.2). An absent field
// is its zero value, or nil where the zero value means something, and the
// spec's defaults are left to the operations that apply them; field comments
// give them. Fields hold strings where the spec has a fixed set of values. In
// a document that fails the schema, a value of the wrong type reads as
// absent, and so does a list holding an item of the wrong type. Marshaled to
// JSON, the model is written as the spec writes it, so a caller can write the
// messages and characters it makes, and a conforming document marshals as the
// same JSON.
//
// The package does no I/O, and is deterministic: randomness comes from a
// source the caller passes. Plays, states and points are safe for concurrent
// use, and the package only reads the documents it is given, so a story or
// session read once can serve any number of plays, checks and calls at once.
package troupe

// Version is the Troupe version this module reads.
const Version = "0.15"
