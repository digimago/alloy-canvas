#!/bin/sh
# Sets up .play/ (gitignored) for trying alloy-canvas: a copy of the loki-demo
# scene as a git working copy on branch "demo", with its own bare "remote" in
# .play/.origin.git so Deploy works without GitHub. Existing files are kept.
set -eu
cd "$(dirname "$0")/.."

[ -d .play/modules ] || { mkdir -p .play && cp -R testdata/loki-demo/scene-5-end/. .play/; }
mkdir -p .play/scratch

if [ ! -f .play/alloy-canvas.json ]; then
	cat > .play/alloy-canvas.json <<'JSON'
{
  "check": {
    "config": "bootstrap/check.alloy",
    "env": {
      "MODULES_DIR": "${root}/modules",
      "LOKI_URL": "http://127.0.0.1:9",
      "LOKI_USERNAME": "check",
      "LOKI_PASSWORD": "check"
    }
  },
  "deploy": { "branch": "demo", "remote": "origin" }
}
JSON
fi

if [ ! -d .play/.git ]; then
	git init -q -b demo .play
	git init -q --bare -b demo .play/.origin.git
	printf '.origin.git/\n' > .play/.gitignore
	# Relative, so it also works inside the container (mounted at /work).
	git -C .play remote add origin ./.origin.git
	git -C .play add -A
	git -C .play commit -q -m "Start from the loki-demo scene"
	git -C .play push -q origin demo
	echo "Made .play/ a git working copy with remote .play/.origin.git (branch demo)"
fi
