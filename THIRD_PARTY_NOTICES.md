# Third-party notices

alloy-canvas is MIT-licensed (see [LICENSE](LICENSE)). It uses and ships the following
third-party software, under their own licences.

## Apache License 2.0

The Apache-2.0 licence text is in [testdata/alloy-examples/LICENSE](testdata/alloy-examples/LICENSE).

| Component | Use | Copyright |
|---|---|---|
| [`github.com/grafana/alloy/syntax`](https://github.com/grafana/alloy) (Alloy v1.22.1) | Parser and printer, compiled into the server | Grafana Labs |
| [`@grafana/alloy-pipeline-graph`](https://www.npmjs.com/package/@grafana/alloy-pipeline-graph) 0.2.2 | Signal/stage inference and themes, bundled into the web app | Grafana Labs |
| `catalog/alloy-v1.22.1.json` | Generated from the component registry of [Grafana Alloy](https://github.com/grafana/alloy) v1.22.1 | Grafana Labs |
| `alloy` binary in the container image (from `grafana/alloy:v1.22.1`) | `alloy fmt` / `alloy validate` | Grafana Labs |
| `testdata/alloy-examples/*.alloy` | Test input, copied unchanged (see its README) | Grafana Labs |

## MIT

React and React DOM (Meta Platforms, Inc.), `@xyflow/react` (webkid GmbH), `@dagrejs/dagre`
(Chris Pettitt and contributors), CodeMirror 6 and Lezer (Marijn Haverbeke and others),
`github.com/fatih/color`, `github.com/mattn/go-colorable`, `github.com/mattn/go-isatty`.

## BSD-3-Clause

`golang.org/x/sys` (The Go Authors).

The container image also contains Debian packages (git, openssh-client, ca-certificates)
under their respective licences.

"Grafana" and "Alloy" are trademarks of Grafana Labs. alloy-canvas is not affiliated with or
endorsed by Grafana Labs.
