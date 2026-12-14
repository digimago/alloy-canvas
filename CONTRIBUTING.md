# Contributing

Thanks for helping. alloy-canvas is young, so please open an issue to talk about a
larger change before you build it; small fixes can go straight to a pull request.
For security problems, see [SECURITY.md](SECURITY.md) instead. Everyone taking part follows the
[code of conduct](CODE_OF_CONDUCT.md).

## Set up

You need Go ≥ 1.27, Node ≥ 24 and, for the validation tests, the `alloy` binary (v1.22.1) on
your `PATH`. Docker or Colima is only needed for `make up`.

```bash
make dev ROOT=testdata
```

runs the Go API on :8080 and Vite with hot reload on http://127.0.0.1:5173. `make play` runs the
container on a throwaway copy of the test data in `.play/`, with a local git remote for Deploy.

## Test

Before you open a pull request:

```bash
make test
```

```bash
cd web && npx playwright install chromium && npm run e2e
```

`make test` runs `go vet`, the Go tests and the TypeScript check; tests that need `git` or
`alloy` are skipped when those are not on your `PATH`. `npm run e2e` builds the UI into the
server and drives it in Chromium. CI runs all of this on every pull request.

The analyzer is checked against golden models in `testdata/golden/`. When you change the model
on purpose, rewrite them with `go test ./server/core -run TestGolden -update` and review the diff.

## How the code works

- **The text is the source of truth.** Every edit on the canvas or in the inspector becomes an
  edit of the `.alloy` text (`server/core/edit.go`); the graph is parsed again from the result.
  Keep edits minimal: change only the bytes that need to change and keep comments.
- **Positions are not part of a project.** Canvas layouts are kept in `~/.alloy-canvas/layouts`,
  never in the user's repository.
- **The server writes only inside the project folder:** `.alloy` files, folders and the paths in
  `alloy-canvas.json`. Paths from requests are checked against the project root; keep it that way.
- See the README's Layout section for the folders, and [docs/spikes.md](docs/spikes.md) for
  why the editor works the way it does. Ideas and plans go in issues.

## Pull requests

- Keep a pull request to one change, with tests for new behaviour (Go tests in `server/`,
  Playwright tests in `web/e2e/` for UI flows).
- Code, comments and documentation are in English.
- Add a line under *Unreleased* in [CHANGELOG.md](CHANGELOG.md) for a change users will notice.
- Never commit secrets, keys or real configurations: use the files in `testdata/`.
- alloy-canvas is not a Grafana product: do not use Grafana logos, and refer to "Grafana Alloy"
  as the tool it edits.

By contributing you agree that your contribution is licensed under the [MIT License](LICENSE).
