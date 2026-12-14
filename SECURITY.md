# Security

## Running it safely

alloy-canvas is a local tool. It reads and writes the files of the project it is given, runs
`alloy validate` and `alloy run` on them (Check, and Run sample, which runs one `loki.process`
block on sample lines in a temporary folder) and, on Deploy, makes a git commit and pushes it with the credentials
you mount. **It has no authentication.** Anyone who can reach its address can do all of that.

- Bind it to `127.0.0.1` (the default, and what `make up` and `docker-compose.yml` do). Do not
  expose it on a network, behind a reverse proxy or in a shared container host.
- Give it only the projects it should edit. `READONLY=1` mounts a project read-only.
- For Deploy, use a deploy key that can push to that one repository only (`GIT_SSH_KEY`), not
  your personal key. Credentials are mounted into the container, never stored in the repository
  or in alloy-canvas' own files.
- Layouts are kept outside the project, in `~/.alloy-canvas/layouts`.
- **Check and Run sample run Alloy on the project**: Check runs the config named in
  `alloy-canvas.json` with its imported modules. Like `alloy run`, only do that for projects you
  trust.

## What it guards against

- **Other web sites in your browser.** The server answers only requests addressed to
  `localhost`, `127.0.0.1` or `[::1]`, so a site that points its own name at your machine (DNS
  rebinding) gets nothing. Add other names with `-hosts` / `ALLOY_CANVAS_HOSTS` only if you
  must. Requests that change something must come from the editor's own page (`Sec-Fetch-Site`,
  else `Origin`), and the pages carry a strict Content-Security-Policy.
- **A project from someone else.** Paths stay inside the project, symlinked `.alloy` files that
  point elsewhere are ignored, and `alloy-canvas.json` cannot set variables that change how
  programs load (`LD_*`, `DYLD_*`, `PATH`, …) in `check.env`. `deploy.remote` must be the name of
  a git remote of the repository and `deploy.branch` a valid branch name; git and alloy are
  never run through a shell.

## Supported versions

alloy-canvas is in early development (0.x). Fixes go to `main` and into the next release; older
versions do not get fixes.

## Reporting a vulnerability

Please do not open a public issue. Report it privately through GitHub:
[Security → Report a vulnerability](https://github.com/digimago/alloy-canvas/security/advisories/new).

Include what you did, what happened and, if you can, a minimal project that shows it. You can
expect an answer within a week. Once a fix is on `main` the advisory is published, with credit
if you want it.

Problems in Grafana Alloy itself belong with Grafana:
see [Alloy's security policy](https://github.com/grafana/alloy/security/policy).
