# Troupe conformance protocol

The conformance suite for the Troupe spec is a set of language-neutral JSON cases in `cases/`. Any implementation can run it by reading each case, setting up its inputs, performing each test's operation, and comparing the result with `expect`. Libraries live in their own repositories and run it as part of their tests.

This document is the contract between the cases and a runner. When a case and this document disagree, report it as a bug in the suite.

## 1. Case files

Cases live in `cases/<area>/<topic>.json`, one folder per area of the spec:

| Area | Covers |
| --- | --- |
| `state` | Recorded state and keyed variables (Format 8) |
| `macros` | Macro parsing and rendering (Format 9) |
| `conditions` | Conditions (Format 10) |
| `activation` | Entry activation and order (Format 7, 11.3) |
| `knowledge` | Who knows a part or a character (Format 7.4, 11.5) |
| `roots` | Roots made from openings (Format 6.3, 11.1) |
| `sessions` | Session lines, players and the cast (Format 11) |
| `checks` | Checks and unknown fields (Format 13, 15.3) |
| `parsing` | Raw files (Format 2.2, 11, 12, 13, 14, 15) |
| `examples` | The spec's worked examples |

The order of cases doesn't matter. A case file is one JSON object, described by [`case.schema.json`](case.schema.json), which `bun run check` applies:

| Field | Type | Meaning |
| --- | --- | --- |
| `description` | string | What the case covers, with spec sections. Informative. |
| `note` | string | Optional. How an expected value was derived, such as a time interval. Informative. |
| `story` | object | The story, as a JSON document. |
| `storyFile` | string | Instead of `story`, a path to a story JSON file, relative to the case file. Treat `story.json` and a `session.jsonl` beside it as package documents (Format 12.3). |
| `session` | object | Optional. `{"header": SessionHeader, "messages": [Message, …]}`. `messages` lists the session's lines after the header, in file order (Format 11). |
| `sessionFile` | string | Instead of `session`: a path to a `.jsonl` session file, relative to the case file. |
| `tests` | array | The tests (section 3). |

`storyFile` and `sessionFile` may point into the repository's `examples/` folder, outside `conformance/`, so a library that copies the suite copies `examples/` with it, under its [CC BY 4.0](https://github.com/TroupesAI/troupe/blob/main/spec/LICENSE) license.

Stories and session headers given as objects leave out `troupe`: before anything else, `check` validation included, the runner sets it to the spec version. If no story is given, the story is `{"troupe": <the spec version>, "kind": "story"}`. Cases that test raw input instead use `parse` tests (section 3.6), which take their input inline.

## 2. Setup for each test

Every test starts from a fresh copy of the case's inputs. Tests with `draws` in one case simulate a single play in order, sharing only the results of draws (Format 7.2). Supply exactly the new draws listed. An empty list or object means no fresh draw.

- **Levels.** A story reader (Format 15.2) skips cases with a session, `root` tests and `parse` tests of `kind: "session"` or marked `"level": "session"`.
- **Conforming inputs.** Every case with tests other than `check` and `parse` has a `check` test expecting no codes. It confirms that the inputs conform (Format 15.1).
- **The scenario** is the one the session names, or the first in the story without a session. A missing scenario follows Format 11.6.
- **`at`** names the message at which to read state, knowledge and the environment (Format 10.1). Omit it for the session's head, which defaults to its last message line. With no messages use the starting state with no players.
- **`for`** names the character a message is being written for, or `narrator`. Where an input names an owner by ID, cases use an unambiguous ID.

## 3. Tests

Each test has `type`, an optional `name` and `note` (informative), the inputs below, and `expect`. Results are compared this way:

- **Equality** is deep JSON equality. Object key order is ignored, array order matters, and numbers compare as IEEE 754 doubles.
- **Subset** comparisons check only the keys `expect` lists; other keys in the actual result are ignored.
- Lists are compared in the order the spec defines, such as cast order.

### 3.1 `state`: state at a message (Format 8.6)

| Input | Meaning |
| --- | --- |
| `at` | Evaluation point (section 2). |
| `absent` | Optional. State keys that must not be present. |

Compare `expect` as a subset of the state flattened by state key (Format 8.5). Include `scene.location`, `scene.present`, `scene.players` and every variable in use. A `"cast"` variable has one key per cast member, such as `state.trust.kai`. A `"*"` variable has one key holding the whole map.

### 3.2 `macro` (Format 9)

| Input | Meaning |
| --- | --- |
| `text` | Entry text. |
| `owner` | A character, world or scenario ID, or `session` for literal text. Defaults to the scenario. |
| `notes` | Instead of `owner`, a character or seat ID whose cast notes contain `text`. |
| `draws` | Zero-based option indices for `random`, left to right. Repeated `text` with the same owner tests the same entry. |
| `at` | Evaluation point (section 2). |
| `for` | Recipient (section 2). Omit when no message is being written. |
| `part` | Instead of the fields above, `{message, index}` selects the text of a saved part. |

`expect` is the resulting string.

### 3.3 `condition` (Format 10)

| Input | Meaning |
| --- | --- |
| `expr` | An entry condition. |
| `at` | Evaluation point (section 2). |
| `char` | The recipient's ID, default `""` for the narrator. A character's own condition reads its owner as `char`. |
| `self` | The owner's ID, or `session`. Defaults to the scenario. |

`hit()` scans for the recipient (Format 7.2). If `expect` is a boolean, the expression must type-check and evaluate to it. A runtime error counts as `false`. If `expect` is `{"checkError": true}`, the expression is a `CONDITION_ERROR` (Format 10.2).

### 3.4 `check`: checks (Format 15.3)

Check the story and session independently. Assert schema `format`, including timestamps. Compare the union of the codes.

- An empty `expect.codes` requires valid input. Otherwise the sorted, distinct codes listed must be reported. Extra diagnostics are allowed except where Format 15.3 requires a single code.
- `expect.includes` lists the primary failures under test as `{code, at}` pairs. Cases can group independent mistakes. Check each listed location without requiring secondary errors from the same mistake.

For a report marked as possibly incomplete (Format 15.3), require at least 1,000 independent failures in that document. Only that document may lack listed codes or locations. Valid input, unreadable input and version failures always require complete reports.

| Location | Form | Example |
| --- | --- | --- |
| In the story | JSON Pointer | `/scenarios/0/entries/1/when` |
| In a session header | `header` followed by a pointer | `header/characters/0/id` |
| In a message | `message:<id>` followed by a pointer | `message:3/set/state.hp` |

Point to the offending value, including a forbidden property, reference or repeated ID. A state key is one pointer segment. Use the containing object for a missing property or forbidden combination, the list for duplicate list items and `min` for contradictory bounds.

For an invalid member name, use the pointer to that member. Count it once even if the reader also reports failures within its value (Format 15.3).

### 3.5 `knows` (Format 7.4, 11.5)

| Input | Meaning |
| --- | --- |
| `message`, `part` | A message ID and the zero-based index of a part. |
| `character` | Instead of a part, the ID of a character. |
| `field` | For `character`, one of `profile` (default), `examples` or `variables`. |
| `at` | Evaluation point for `character` (section 2). |

`expect` lists who knows it in code point order. Include the character IDs and `narrator` when applicable. For `"everyone"` follow Format 7.4.

### 3.6 `parse`: raw input (Format 2.2, 11, 12, 13, 14, 15)

| Input | Meaning |
| --- | --- |
| `kind` | `story` or `session` for a standalone file, `package` for either ZIP form (Format 12.1). |
| `text` | The input as a string, encoded as UTF-8 to get its bytes. |
| `base64` | Instead of `text`: the input's bytes, in base64. Used for bytes that aren't valid UTF-8 text and for binary formats. |
| `level` | Optional. `"session"` when a test requires a session reader (Format 15.2). |
| `reader` | For compatibility tests only, the version to read and write as, using this draft's fields and rules. Otherwise use the spec version. |

Read and check the input as in Format 15.3. Compare codes as in section 3.4. The `reader` fixtures exercise the rules from 1.0 without changing which files a draft reader accepts.

When given, `expect.failures` counts independent failures in a single document (section 3.4). A count below 1,000 requires a complete report. A complete report must have at least that many distinct code and location pairs. Different lines count as different locations even without message IDs.

For a package, classify it by its root documents and compare the result with `expect.package` when given. A story reader stops there for a session package. Otherwise check the archive, each document separately, the media paths and any explicit story IDs (Format 12.3, 15.3). Compare `expect.codes` with the union of codes. Where given, `expect.documents` also checks the codes for each named document.

With `expect.rewrite`, a writer that saves existing documents or packages changes only the `name` of each root document to `Edited` and saves (Format 15.1). Reopen at the saved version. When a file came from a newer minor, the reader reopening it recognizes the fixture's `annotation` fields.

Compare the complete JSON, including line order, unknown fields and `ext`, with the input. Allow only the name change and the update of `troupe` to the higher of the input and writer versions. Compare every other package file by name and uncompressed bytes.

### 3.7 `active` (Format 7, 11.3)

| Input | Meaning |
| --- | --- |
| `at` | Evaluation point (section 2). |
| `for` | Recipient (section 2), default `narrator`. |
| `retrieved` | References of entries the app finds relevant, none by default. |
| `draws` | For each entry with `chance` strictly between 0 and 100 that needs a new draw, its reference mapped to a number in [0, 100). The entry passes if the supplied number is less than `chance`. |

`expect` lists active entry references (Format 2.4). List character, world and scenario entries together in code point order, then session entries in order of last addition. This comparison tests replacement order without prescribing placement across owners.

### 3.8 `root` (Format 6.3, 8.6, 11.1, 11.2)

| Input | Meaning |
| --- | --- |
| `opening` | ID of the opening to play. Omit for a start without an opening. |
| `players` | IDs of the characters people play, in order, before any changes by the message. |
| `set` | Optional starting values chosen by the players. |
| `changes` | Optional state keys and values set by the message itself. |
| `draws` | Zero-based option indices for `random` in the retained parts, in part order and left to right. |

Use the case's scenario and any header definitions to start a new path. Compare `expect` with the root's complete `set` and any opening `content`.

With `expect.writeError`, the write must fail without saving any part of the message or drawing again.

## 4. Numbers and text

- Compare numbers as doubles after parsing, so `8` and `8.0` are equal (Format 2.2).
- Compare strings code point by code point after JSON unescaping, without normalization.

## 5. Interchange before 1.0

Run the suite with an independent implementation. Exercise the compatibility cases with 1.0, a later 1.x and 2.0 before release.

Also export real chats, import those files and export again. Include a retry, a late join, a secret and an edited story. Check that the two exports agree on branches, selected head, literal content, speakers, knowledge, scene, recorded values, timestamps, entries, media and opaque data. Verify that a failed write leaves the session intact.

## 6. Adding cases

- Put a case in the folder for its area, named after its topic: `state/open-maps.json`.
- Prefer small inline stories.
- Test failed checks in separate cases, with `check` and `parse` tests; other tests need conforming inputs (section 2).
- Keep inputs to what the tests read.
- When an expectation depends on ambiguous spec text, fix the spec text.
- Cite current sections in `description`, as `Format 7.2`.
