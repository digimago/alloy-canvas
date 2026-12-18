# alloy-canvas

[![CI](https://github.com/digimago/alloy-canvas/actions/workflows/ci.yml/badge.svg)](https://github.com/digimago/alloy-canvas/actions/workflows/ci.yml)

A drag-and-drop canvas editor for [Grafana Alloy](https://grafana.com/docs/alloy/) pipelines.
Not an official Grafana product.

**Status:** early release (0.x): it works, but things may still change between versions. Open `.alloy` files or module directories, see them as a graph,
edit them on the canvas, in the inspector or in the code panel, check them with Alloy and deploy
them as a git commit and push. How it was built and tested is in
[docs/spikes.md](docs/spikes.md); changes per version are in [CHANGELOG.md](CHANGELOG.md).

## Run it

In Docker or Colima (the project must live under your home directory with Colima):

```bash
make up PROJECT=~/path/to/your/alloy/files
```

A folder with spaces goes in quotes: `make up PROJECT="~/Documents/My configs/alloy"` (a `\ ` as
you would type it in a shell works too).

Then open http://127.0.0.1:8080. `make down` stops it. Edits are written to the mounted folder
(as your user); add `READONLY=1` to mount it read-only. There is no authentication yet, so the
port is bound to `127.0.0.1` only (see [SECURITY.md](SECURITY.md)).

If Docker says a mounted folder does not exist although it does, Docker cannot see it: with
Colima it must be under your home folder, and macOS must allow Colima or Docker into
`Documents`, `Desktop` or `Downloads` (System Settings → Privacy & Security → Files and Folders).
If a build fails at an early step for no clear reason, `docker builder prune -af` clears a
full or damaged build cache.

`PROJECT` can also be a folder with several git repositories (up to four levels down): each
repository with `.alloy` files (or an `alloy-canvas.json`) becomes a project, and the app asks
which one to open; the menu at the top switches. A folder without repositories, or a repository
itself, is a single project.

To deploy, mount the git working copy (the folder with `.git`) or a folder above it. Commits are made as
your `git config user.name`/`user.email`. To push over SSH, give one deploy key; it is mounted
read-only and never copied into the image:

```bash
make up PROJECT=~/src/my-alloy-repo GIT_SSH_KEY=~/.ssh/my_deploy_key
```

`make play` tries everything on a copy of the test data in `.play/`: a git repository on branch
`demo` with its own local remote in `.play/.origin.git`, so Deploy works without GitHub.

For development (Go ≥ 1.27, Node ≥ 24):

```bash
make dev ROOT=testdata
```

This runs the Go API on :8080 and Vite on http://127.0.0.1:5173. `make test` runs the Go tests
and the TypeScript check; `make build` produces one binary with the UI embedded. The browser
test (`cd web && npm run e2e`) needs Playwright's Chromium once: `npx playwright install chromium`.

## Using it

- Pick a file or a folder on the left. A folder opens every file in it; files in one directory
  share their `declare`s, as with `import.file` on a directory.
- `declare` blocks are containers with their `argument`s and `export`s as ports. Lines follow the
  data: from a component's `forward_to` to the receiver it sends to. Dashed lines are references
  inside a larger expression.
- Click a node to inspect it. Only what is written in the file is shown; turn on **Show defaults**
  to see the other attributes, greyed out with Alloy's default value.
- Press **C** (or the Code button) for the code panel. Selecting a node highlights its block;
  clicking in the code selects the node. Drag its left edge to make it wider; drag it to the far
  left, double-click the edge or use ⤢ to maximize it over the canvas. The inspector's left edge
  can be dragged too (double-click resets it).

Editing:

- **Components** (left) lists the catalog and the module's own `declare`s. Drag one onto the canvas
  or into a `declare` (double-click adds it too). Positions are kept on your machine, in
  `~/.alloy-canvas/layouts/` (`LAYOUT_DIR=` to change), not in the repository: they never show up
  in a diff or a commit. A `<file>.alloy.canvas.json` already in a repository is still read.
- Connect by dragging from an output (right) to an input (left): `forward_to` to a `receiver`, or
  `targets` to `targets`. Only matching types connect. Click a line and press ⌫ to remove it.
- **Test** next to a regex field (`stage.regex`, `stage.replace`, `stage.drop`, `stage.multiline`
  and relabel rules) opens a tester in the code panel: paste log lines or load a file, and see per
  line what matches and what each group captures, as Alloy would (Go's RE2, with each block's own
  rules: relabel expressions must match the whole value). **Apply** writes the expression back.
  Expressions are typed without quotes or backticks, here and in the inspector; a broken one is
  explained in plain words with the spot marked, also right under the field in the inspector.
  The sample stays in the browser; it is never written to the project.
- **▶ Run sample** on a `loki.process` (or "Run the sample through the whole loki.process" in the
  tester) runs the sample through all its stages with the real `alloy` binary, follows
  `forward_to` into the next `loki.process` blocks (also into and out of modules, as wired in the
  opened file or the Expand view), and shows every entry after each stage of each block: line, labels, structured metadata and extracted fields, with what the
  stage changed marked, and the lines it dropped or joined. Give the sample the labels your logs
  arrive with, as `stage.match` selects on them. Only `loki.process` blocks run: where the chain
  ends (a `loki.write`, or a module's own `forward_to` argument) is listed, nothing is sent; a run
  takes about a second (longer with `stage.multiline`, which waits for `max_wait_time`).
- **?** in the inspector opens the component's page in the Alloy documentation on grafana.com,
  for the Alloy version of the catalog.
- In the inspector, type a value and press Enter; × removes it so Alloy's default applies. With
  **Show defaults** on, click a default to set it. Strings, regexes and URLs are typed without
  quotes (a `` `…` `` string stays one); **ƒ** switches a field to a raw expression. Maps and lists
  (`stage.json`'s `expressions`, `stage.labels`' `values`, `stage.label_drop`'s `values`, …) are
  edited as rows with **+** and **×**: the app writes the braces, commas and quotes. A map with
  comments, or a value that is not a plain map or list, is edited as one expression. Nested blocks can be added, moved and removed; edit the label to
  rename (references follow).
- Drag a component from the palette onto a connection to put it in between: the connections it
  fits into are highlighted while you drag, and on drop it is wired both ways (a `loki.process` on
  a logs connection takes over its `forward_to`; a `discovery.relabel` on a `targets` connection
  takes the targets and hands on its `output`). It only drops where the types fit on both sides:
  a `prometheus.relabel` cannot go on a logs connection. One undo step takes it back.
- Select a node and press ⌫ to delete it; if other blocks refer to it you choose whether those
  references go too.
- Type in the code panel: it is saved after a short pause (⌘S at once). While the code does not
  parse, the canvas shows the last valid version and cannot be edited.
- ⌘Z / ⇧⌘Z undo and redo every change, from the canvas, the inspector or the code.
- **+ File** and **+ Folder** above the file tree create an empty `.alloy` file or a folder (git
  keeps a folder only once it holds a file).
- Hover a file or folder in the tree for ✎ (rename; edit the whole path to move it – positions
  move along) and 🗑 (delete, after a confirmation). Only `.alloy` files and folders holding nothing
  else can be deleted. A deletion or rename is deployed like any other change; until then git still
  has the committed version. Imports follow a rename: an `import.file` or `import.git` path that
  loaded the moved file or folder is rewritten (the string piece that names it, also inside
  `file.path_join(...)`), and so are `check.config` and `${root}/…` values in `check.env` of
  `alloy-canvas.json`. A path the editor cannot rewrite, such as one built from several `sys.env`
  values, is reported; environment variables set where Alloy runs are yours to change.
- Deleting a file or folder that other files use lists those blocks first: imports that load it
  and module instances made from its declares. **Delete and remove** also removes them, with every
  reference to them (a `forward_to` entry pointing at the removed instance); **Delete only**
  leaves them, to fix by hand.
- **Expand** (E) shows the pipeline as Alloy runs it: the opened file with every module instance
  opened up in place, nested modules too, so data is drawn from the real source to the real
  destination across files. Arguments and exports are passed through rather than drawn. The view is
  read-only; selecting a block shows its code in its own file.
- Imports are followed: for `import.file`, the components of the module (`modules.parse_app`)
  get their real inputs and outputs, are listed in the palette under "Imported as …", and the
  inspector links to the file that declares them. The filename is worked out from literals,
  `module_path`, `file.path_join`, `coalesce` and `sys.env` – with the values from `check.env` in
  `alloy-canvas.json`, so `filename = sys.env("MODULES_DIR")` works when the check is set up.
  `import.git` is followed when its `path` exists in the project (assuming it is this repository).

Checking and deploying:

- **Check** checks the whole project with Alloy: the syntax of every file (and whether `alloy fmt`
  would change it), `alloy validate` on each root config, and – if configured – a check run that
  starts a second Alloy on the working copy, which also loads imported modules (`alloy validate`
  does not look inside them). Errors in a module point at the file and line that caused them.
- **Deprecated functions:** Alloy grouped its standard library into namespaces, and the old names
  (`split`, `env`, `to_lower`, `json_decode`, …) are deprecated: Alloy still runs them, but may
  drop them. The app warns while you edit ("You're using a deprecated function: split. Change it to
  string.split for future compatibility."), under the field in the inspector with a link to the
  Alloy docs, and renames them with one click (**Use string.split**, or **Update all** for a block
  or for the open files; one undo step). Each new name is the same function, so nothing else
  changes. These warnings do not block Check or Deploy (`alloy validate` fails on warnings alone;
  the app does not).
- **Function calls:** a call of an Alloy function typed into a text field or a list row is written
  as a call, not as text in quotes. Text in quotes that is really a call (`"sys.env(\"X\")"`) gets a
  warning and a **Make it a function call** button; a call with too few or too many arguments is an
  error (`alloy validate` lets it pass, but the component fails when it runs); a function that
  returns a list, put inside `[ ]`, gets **Use it as the whole value**.
- **Hover help in the code panel:** hover a function call to see its arguments, what it does and
  a link to its section in the Alloy docs; hover an underlined spot to see what is wrong, with the
  fix as a button (**Use string.split**, **Make it a function call**, …) that edits the code in
  place, one undo step.
- **Relabel rules** (`rule` in `loki.relabel`, `discovery.relabel`, `prometheus.relabel`, …, and
  `write_relabel_config`): the action is a choice with one line on what it does, the fields that
  action uses are shown to fill in, and each rule's title sums it up (`drop if ["job"] =~ "test.*"`).
  A rule Alloy would refuse is an error while you edit, such as an empty rule (a replace without
  `target_label`) or `hashmod` without `modulus`: `alloy validate` lets these pass, but Alloy
  refuses to start the component.
- Blocks with nothing required show their fields to fill in, without **Show defaults**.
- **New components start valid:** a `forward_to` is written as `[]` right away (Alloy requires it).
  While it is empty and that leaves the component without outputs, you get a warning: a source
  whose logs go nowhere, a component whose input is dropped, or one that nothing uses. A
  `loki.relabel` used only for its `rules` (in `relabel_rules`) needs `forward_to = []` and gets
  no warning.
- Warnings are orange and errors red, on the node, under the field, in the code and in the header.
- **Deploy** shows the changes against the last commit side by side, runs the check, and commits
  and pushes the changed `.alloy` files to the deploy branch. It refuses
  while the check fails, when another branch is checked out, and never force-pushes or pushes
  tags. If the remote has moved on, the commit is kept locally and you pull first.

Settings go in an optional `alloy-canvas.json` at the project root (commit it; no secrets):

```json
{
  "check": {
    "config": "alloy/bootstrap/check.alloy",
    "env": { "MODULES_DIR": "${root}/alloy/modules", "LOKI_URL": "http://127.0.0.1:9",
             "LOKI_USERNAME": "check", "LOKI_PASSWORD": "check" },
    "timeout": "30s"
  },
  "deploy": { "branch": "demo", "remote": "origin", "collectorUrl": "http://127.0.0.1:12345" },
  "stability": "generally-available",
  "community": false
}
```

`check.env` is added to the check run's environment (`${root}` is the project folder); use dummy
values for credentials, the check run sends nothing. `collectorUrl` adds a link to the Alloy UI
of a collector that pulls the branch.

## Layout

| Path | What |
|---|---|
| `server/core` | Parses files with `alloy/syntax` into the graph model (nodes, edges, problems) |
| `server/api` | JSON API and the embedded web app |
| `catalog/` | Component catalog generated from the Alloy v1.22.1 registry |
| `web/` | React + `@xyflow/react` front end |
| `testdata/` | Test corpus and golden models |
| `spikes/` | Phase 0 experiments |

Contributions are welcome: see [CONTRIBUTING.md](CONTRIBUTING.md) and the
[code of conduct](CODE_OF_CONDUCT.md). Report security problems privately, as described in
[SECURITY.md](SECURITY.md). Changes are listed in [CHANGELOG.md](CHANGELOG.md).

Licence: MIT (see [LICENSE](LICENSE) and [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)).
