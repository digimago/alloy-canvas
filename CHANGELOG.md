# Changelog

Notable changes to alloy-canvas. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/); versions follow
[Semantic Versioning](https://semver.org/).

## [Unreleased]

### Fixed

- `make up` with a folder whose path has spaces (`PROJECT="~/Documents/My configs/alloy"`, also
  typed with `\ `) mounted a wrong path; a `~` that the shell had not expanded did not work either.
  Paths are now resolved by the shell (`scripts/path.sh`) instead of make.

## [0.2.0] - 2026-12-17

### Added

- Maps and lists in the inspector are edited as rows, one key and value (or one item) per row,
  with + and ×; the app writes the braces, commas and quotes, and keys that need quotes get them.
- A broken regular expression is explained in plain words (what is wrong and how to fix it) with
  the spot marked, in the regex tester and right under the field in the inspector. Quotes pasted
  along with an expression and doubled backslashes get a warning.
- Drop a component from the palette on a connection to put it in between, wired both ways in
  one undo step. While dragging, the connections it fits into are highlighted; connections of
  another type (a metrics component on a logs connection) refuse the drop.
- Deprecated standard library names (`split`, `env`, `to_lower`, …) are marked as warnings while
  you edit ("You're using a deprecated function: … Change it to … for future compatibility."),
  explained under the field in the inspector with a link to the Alloy docs, and renamed to their
  namespaced names (`string.split`, `sys.env`, …) with one click, for a field, a block or all open
  files.
- Hints about function calls: text in quotes that is really a call (with **Make it a function
  call**), a wrong number of arguments (an error: Alloy only fails on it when the component runs),
  and a list-returning function put inside `[ ]` (with **Use it as the whole value**).
- Hover help in the code panel: a function's arguments, what it does and its section in the Alloy
  docs; an underlined problem's explanation, with its fix as a button that edits the code.
- Links to the Alloy docs go to the function's own section (`…/stdlib/string/#stringsplit`).
- `GET /api/stdlib`: Alloy's standard library (names, arguments, what they return, deprecated
  names), checked against Alloy by a test.
- A relabel rule editor: the action as a choice with what it does, only the fields that action
  uses (to fill in, without **Show defaults**), and a summary on each rule's title line.
- Relabel rules Alloy refuses when it starts a component are errors while you edit (an empty rule,
  `hashmod` without `modulus`, `labeldrop` with other fields, …): `alloy validate` lets them pass.
  Checked against Alloy v1.22.1 with 27 rules. The actions are served at `GET /api/relabel`.
- A warning when an empty `forward_to` leaves a component without outputs: a source whose data
  goes nowhere, a component whose input is dropped, or one nothing uses. A relabel component used
  only for its `rules` gets none.

### Changed

- A call of an Alloy function typed into a text field or a list row is written as a call, not as
  text in quotes.
- Warnings are orange, errors red: a node with only warnings gets an orange dot instead of a red
  one.
- Blocks with nothing required show their fields to fill in, without **Show defaults**.
- A new component's required `forward_to` is written as `[]` right away, so it starts valid.
- Regexes, URLs and optional strings are edited without quotes or backticks, like other strings;
  a `` `…` `` string stays one when it is written back.

### Fixed

- Check failed with one unplaced error when `alloy validate` found only warnings, such as
  deprecated functions, which also blocked Deploy. Warnings are now listed at their place and no
  longer fail Check.

## [0.1.0] - 2026-12-14

The first version.

### Added

- Canvas view of `.alloy` files and module folders, parsed with Grafana Alloy's own parser, with
  a component catalog generated from Alloy v1.22.1.
- Editing on the canvas, in the inspector and in a slide-in code panel: add, connect, rename and
  delete components and change their arguments. Every edit is a minimal change of the text, so
  comments and formatting stay. Undo and redo.
- Check with `alloy validate`, a diff of the changes and Deploy as a git commit and push, with an
  optional deploy key mounted into the container.
- Projects: a folder with several git repositories is a workspace, with a project picker.
- New files and folders, rename and delete in the file tree. Renaming updates the import paths
  in other files and in `alloy-canvas.json`; deleting can also remove the blocks that used what
  was deleted.
- Imports (`import.file`, `import.git`) are followed, so imported modules show their arguments
  and exports.
- Expand (E): a read-only view of the whole pipeline, with module instances opened up in place.
- A regex tester: **Test** next to the expression of `stage.regex`, `stage.replace`, `stage.drop`,
  `stage.multiline` and relabel rules opens it in the code panel. Paste log lines or load a file
  and see per line what matches, what each group captures and, for relabel rules, the
  replacement. It runs Go's regular expressions with the rules of each block, as Alloy does.
  Apply writes the expression back, keeping `…` raw strings.
- Run sample: the sample through every stage of a `loki.process`, run by the real `alloy`
  binary, following `forward_to` into the next `loki.process` blocks, also through module
  instances. Shown block by block and stage by stage with labels, structured metadata and
  extracted fields, what each stage changed, the lines dropped or joined, and where the chain
  ends. Errors point at the line in the file.
- Canvas positions are kept in `~/.alloy-canvas/layouts`, out of the repositories.
- The code panel and the inspector can be resized by dragging their left edge; the code panel
  can be maximized.
- A **?** in the inspector links to the component's or config block's page in the Alloy
  documentation on grafana.com, for the Alloy version of the catalog.
- Container image and `make up`/`make play`; `SECURITY.md`, `CONTRIBUTING.md`, this changelog,
  a code of conduct and CI.

### Security

- The server answers only requests for `localhost`, `127.0.0.1` or `[::1]` (more with `-hosts`),
  so other web sites cannot reach it through DNS rebinding, and refuses cross-site requests that
  change something. Pages carry a Content-Security-Policy.
- `alloy-canvas.json` cannot set loader variables (`LD_*`, `DYLD_*`, `PATH`, …) in `check.env`,
  and `deploy.remote` / `deploy.branch` must be a remote name and a valid branch.
- Symlinked `.alloy` files that point outside the project are ignored.

[Unreleased]: https://github.com/digimago/alloy-canvas/compare/v0.2.0...main
[0.2.0]: https://github.com/digimago/alloy-canvas/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/digimago/alloy-canvas/commits/v0.1.0
