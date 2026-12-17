# alloy-canvas – see README.md
ROOT    ?= testdata/loki-demo/scene-5-end
ADDR    ?= 127.0.0.1:8080
IMAGE   ?= alloy-canvas:dev
GO      := GOWORK=off go
BIN     := bin/alloy-canvas

.PHONY: help dev server web test build ui image up play down clean

help: ## List targets
	@grep -hE '^[a-z]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-8s %s\n", $$1, $$2}'

dev: ## Run the Go server (ROOT=...) and Vite with hot reload; open http://127.0.0.1:5173
	@trap 'kill 0' EXIT; \
	$(GO) run ./server -root "$(ROOT)" -addr "$(ADDR)" & \
	cd web && npm run dev

server: ## Run only the Go server with the built UI
	$(GO) run ./server -root "$(ROOT)" -addr "$(ADDR)"

web/node_modules: web/package-lock.json
	cd web && npm ci
	@touch $@

test: web/node_modules ## Go tests + TypeScript check
	$(GO) vet ./server/... ./catalog/...
	$(GO) test ./server/... ./catalog/...
	cd web && npm run typecheck

ui: web/node_modules ## Build the web app into server/ui/dist
	cd web && npm run build
	@touch server/ui/dist/.keep

build: ui ## One binary with the UI embedded: bin/alloy-canvas
	CGO_ENABLED=0 $(GO) build -trimpath -o $(BIN) ./server

image: ## Build the container image
	docker build -t $(IMAGE) .

# GIT_SSH_KEY=~/.ssh/<deploy key> lets Deploy push over SSH (with GIT_KNOWN_HOSTS,
# default ~/.ssh/known_hosts). Commits are made as your git user.name/user.email.
GIT_KNOWN_HOSTS ?= $(HOME)/.ssh/known_hosts
# Canvas positions are kept here, per project, not in the repositories.
LAYOUT_DIR ?= $(HOME)/.alloy-canvas/layouts
COMPOSE = docker compose -f docker-compose.yml $(if $(GIT_SSH_KEY),-f docker-compose.git.yml)

up: ## Run in Docker/Colima (PROJECT=dir; READONLY=1 mounts it read-only; GIT_SSH_KEY=key to push)
	@# Paths are resolved by the shell (scripts/path.sh): make's path functions break on spaces.
	@dir="$$(scripts/path.sh "$(or $(PROJECT),$(ROOT))")"; \
	test -d "$$dir" || { echo "make up: $$dir is not a folder (PROJECT=...)" >&2; exit 1; }; \
	layout="$$(scripts/path.sh "$(LAYOUT_DIR)")"; mkdir -p "$$layout"; \
	key="$(if $(GIT_SSH_KEY),$$(scripts/path.sh "$(GIT_SSH_KEY)"))"; \
	echo "make up: $$dir$(if $(READONLY), (read-only))"; \
	PROJECT_DIR="$$dir" PROJECT_NAME="$$(basename "$$dir")" \
	LAYOUT_DIR="$$layout" HOST_UID="$$(id -u)" HOST_GID="$$(id -g)" READ_ONLY="$(if $(READONLY),true,false)" \
	GIT_AUTHOR_NAME="$$(git config user.name)" GIT_AUTHOR_EMAIL="$$(git config user.email)" \
	GIT_SSH_KEY="$$key" GIT_KNOWN_HOSTS="$$(scripts/path.sh "$(GIT_KNOWN_HOSTS)")" \
	$(COMPOSE) up --build -d || { echo "make up: if Docker cannot find a folder it should mount, Docker or Colima may not see it:" >&2; \
	  echo "  it must be under your home folder (Colima shares only that), and macOS must allow Colima or Docker" >&2; \
	  echo "  into Documents, Desktop or Downloads (System Settings > Privacy & Security > Files and Folders)." >&2; exit 1; }
	@echo "alloy-canvas on http://127.0.0.1:8080"

play: ## Try it on a copy of the test data in .play/: a git repo with a local remote
	scripts/play.sh
	$(MAKE) up PROJECT=.play

down: ## Stop the container
	PROJECT_DIR=. LAYOUT_DIR=. docker compose down

clean: ## Remove build output
	rm -rf bin web/dist
	find server/ui/dist -mindepth 1 ! -name .keep -delete
