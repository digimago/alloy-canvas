# Phase 0 spikes – results

Run 2026-12-12 against Alloy **v1.22.1** (commit `0fa97b293b92`). `alloy/syntax` is pinned to that
commit as `github.com/grafana/alloy/syntax v0.1.4-0.20261209211338-0fa97b293b92`: the
published `syntax` tags stop at v0.1.3, so a pseudo-version of the Alloy release commit is the
way to stay in step with the `alloy` binary.

Code: [`spikes/`](../spikes). Corpus: [`testdata/`](../testdata) (46 files).

## Summary

| Spike | Result | Decision |
|---|---|---|
| S1 Round trip | **Pass** – 45/45 parseable files print byte-identical to `alloy fmt` | Use `alloy/syntax` parser + printer as the formatter |
| S2 Edits keep comments | AST editing **fails**; text splicing **passes** | **Text splicing** + re-format (decision 1 refined) |
| S3 Pipeline-graph package | Viewer only, cannot be made editable | Own canvas on `@xyflow/react`; reuse the package's helpers and themes |
| S4 Catalog from registry | **Pass** – 187 components with args, nested blocks, defaults and exports | Generate the catalog; drop the hand-written one (decision 6 changed) |

## S1 – Round trip

`spikes/s1`: parse every corpus file with `parser.ParseFile`, print with `printer.Fprint`,
compare with `alloy fmt <file>`.

- 45 pass, 0 fail. `broken/syntax-error.alloy` is rejected by both (expected).
- All `loki-demo` files at the four scene tags are already fmt-clean.
- Only difference: the printer does not end the file with a newline, `alloy fmt` does. The
  server appends one.

So the Go server can format in-process; `alloy fmt` is not needed at runtime (it is still used
by `/api/validate`).

## S2 – Do edits keep comments?

`spikes/s2` applies four edits to `testdata/edge/comments-everywhere.alloy`, each in two ways.
Results are in `spikes/s2/out/` (not committed; regenerate with `go run .`).

| Edit | AST edit + print | Text splice + re-format |
|---|---|---|
| 1. Add a block after `loki.source.file "app"` | OK | OK |
| 2. Remove `loki.source.file "app"` | **Wrong**: its leading comment `// Comment owned by the source.` stays behind, and the inline `// first receiver` from inside the removed block is left floating in the file | OK – block and its leading comment go, nothing else moves |
| 3. Replace the value of `path_targets` | **Wrong**: the trailing `// trailing comment` moves to its own line below | OK – trailing comment stays on the line |
| 4. Append to a multi-line `forward_to` | OK | OK |

Why the AST route fails: the printer keeps comments in a separate list (`File.Comments`) and
writes each one before the first token whose byte offset is past it. Removing or replacing
nodes breaks that offset ordering, and new nodes have no (or foreign) positions.

**Decision:** operations use the AST only to find byte ranges (`ast.StartPos/EndPos`, `RCurlyPos`,
`RBrackPos`, comment groups), edit the original text, then parse + print the result. Rules found
while writing the spike, to carry into the real code:

- A block's "own" comments are the comment group that ends on the line directly above it with no
  blank line in between. Remove them with the block, plus one following blank line.
- Append to a list after the last element; if a trailing comma exists, insert after it, so
  comments after elements stay put.
- Replace an expression by its exact `[StartPos, EndPos]` range (EndPos is inclusive).
- After every splice: re-parse. A parse failure means a bug in the operation – reject the op and
  return the old text, never a broken file.

## S3 – `@grafana/alloy-pipeline-graph` 0.2.2

Inspected the published bundle and type definitions (Apache-2.0; the source repo
`grafana/alloy-pipeline-graph` named in `package.json` is not publicly visible).

- Props: `graph`, `onNodeClick`, `compact`, `animateEdges`, `theme`, `ui` (Icon/Tooltip
  overrides), `className`, `style`. No pass-through to React Flow.
- The bundle hard-codes `nodesDraggable: false` and `nodesConnectable: false`. No custom node
  types, no handles per argument, no `onConnect`.
- Useful exports: `inferPipelineStage`, `inferSignalsFromComponentName`, `inferEdgeSignals`,
  `getSignalColor`, `getStageStyle`, `lightTheme`/`darkTheme`, `PipelineGraphLegend`, and the
  `PipelineNode`/`PipelineEdge` types.

**Decision:** build our own canvas on `@xyflow/react` from Phase 1 (one renderer for read-only
and edit mode, instead of switching components in Phase 2). Import the package for its signal
and stage inference and its themes, so our nodes look like Alloy's UI and Fleet Management.
Pin to 0.2.2. The package was not rendered against the corpus: once it was clear it cannot be
used for editing, that test no longer decides anything.

## S4 – Catalog from Alloy's registry

[`spikes/s4-catalog-gen.go`](../spikes/s4-catalog-gen.go) is copied to `cmd/catalog-gen/` in a
checkout of `grafana/alloy` v1.22.1 and run with `go run` (it must live inside the Alloy module
because it imports `internal/component` and `internal/component/all`). The first build downloads
Alloy's full dependency tree – a few minutes, once. Output:
[`catalog/alloy-v1.22.1.json`](../catalog/alloy-v1.22.1.json). (Phase 2 fixed the `stability`
field, which held the quoted text, and "community" for community components; the JSON was
corrected in place to match.)

How it works: `component.AllNames()` + `component.Get()`; for each registration, call
`SetToDefault()` on a fresh Arguments value and walk the struct by reflection, reading the
`alloy:"name,attr|block|enum|squash,optional"` tags. Default values are encoded as Alloy text with
`syntax.MarshalValue`. Repeated blocks and nil block pointers are described from a defaulted
new element.

Checked by hand:

- `loki.write`: export `receiver` of type `loki.LogsReceiver`; repeated block `endpoint` with
  required `url` and defaults `batch_wait = "1s"`, `batch_size = "1MiB"`,
  `remote_timeout = "10s"`, `max_backoff_retries = 10`, `retry_on_http_429 = true` (match the docs).
- `loki.process`: required `forward_to` of type `[]loki.LogsReceiver`; enum `stage` with all 31
  stage types; `regex` has required `expression`, optional `source` and `labels_from_groups`;
  `match` has required `selector` and nests `stage` again.

The Go types give exactly what the connection type check in Phase 2 needs: an export of type
`loki.LogsReceiver` fits an argument of type `[]loki.LogsReceiver` or `loki.LogsReceiver`.

To fix in the real generator (Phase 4 / when the catalog is wired in):

- Recursive blocks (`stage.match` contains `stage`) are expanded to a fixed depth, which makes
  the file 750 KB. Emit each block type once and refer to it by name.
- Enum children are named without their prefix (`regex`, not `stage.regex`): join them.
- 5 community components report no stability level; label them `community`.
- `declare`, `argument`, `export`, `import.*` are language constructs, not registry components:
  describe them by hand.
- Add a docs URL per component (`https://grafana.com/docs/alloy/v1.22/reference/components/<area>/<name>/`).

The catalog is generated data from Apache-2.0 code; it goes in `THIRD_PARTY_NOTICES` with the
other Grafana pieces.

## Other findings

- `loki-demo`'s `make check` (in `laptop/Makefile`) runs a second `alloy run` on
  `bootstrap/check.alloy` with `MODULES_DIR` pointing at the working copy, waits for
  `/-/ready`, and greps the log for `failed to (parse|process|evaluate)`. `alloy validate` does
  not look into imported modules, so `/api/validate` must do the same as `make check`. This works
  inside the container because the image ships the `alloy` binary.
- Colima shares only the home directory with containers, so a project mounted into the
  alloy-canvas container must live under `~`.
