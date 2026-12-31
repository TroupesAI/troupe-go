# Plan

What troupe-go still has to build, and what the platform needs from it, which the API is judged against. Once an item is built, delete it: the code, its tests and its doc comments then say what it does, and the commit body says why.

## Still to build

- Revisit the cost of storing and updating session entries when the platform starts keeping them in stored states. A path can accumulate 100,000 entries (Format 14).

## What the platform needs

The platform's API (its architecture is in `docs/stack.md` of the platform repository) uses the library to:

- **Import** a single file or a package that a person uploads, show its diagnostics with their locations, and store it as `json`. Fields it queries come from the typed model: name, rating, tags.
- **Start a session** from an opening.
- **Prepare each generation:** the state at the evaluation point, the entries retrieval would activate and the active entries, each with its reference, its priority and where it is placed, macros rendered for the character being written for, and what each character knows. The state at a message must be computable from its parent's state and that message's changes. Replaying the whole path for every message won't do.
- **Record a message**, after checking the changes a player or model proposes.
- **Show the state** at a message to the people playing: each state key it holds, with its variable and its value, and one value or key at a time as a macro renders it, so that a hidden character's name can be left out.
- **Edit** a stored story.json as people type, though a draft may not conform yet: check the ID of each object added, rename an ID with every reference to it, and offer the state keys an opening's `set` can write, each with its variable. The platform applies the editor's JSON Patches itself, then reads and checks the result.
- **Export** a story or session package with its media.
