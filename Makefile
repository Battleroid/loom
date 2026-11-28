# Toolchains run in containers; nothing is installed on the host.
DEV_IMAGE  := loom-dev:$(shell sha256sum docker/dev.Dockerfile | cut -c1-12)
NODE_IMAGE := node:24.22.3-alpine3.24
CACHE      ?= $(HOME)/.cache/loom
TAG        ?= dev
IMAGE      ?= loom:$(TAG)
SYNC_IMAGE ?= loom-sync:$(TAG)
PKG        ?= ./...
ARGS       ?=

# Create the cache dirs as the invoking user before any container mounts them;
# otherwise docker creates $(CACHE) as root on a fresh machine (a CI runner) and
# npm and go inside the container, running as that user, cannot write to it.
$(shell mkdir -p $(CACHE)/go-build $(CACHE)/go-mod $(CACHE)/npm)

DOCKER_RUN := docker run --rm -u $(shell id -u):$(shell id -g) \
	-e HOME=/tmp -e GOCACHE=/cache/go-build -e GOMODCACHE=/cache/go-mod \
	-e npm_config_cache=/cache/npm -e GOFLAGS=-buildvcs=false \
	-v $(CACHE):/cache -v $(CURDIR):/src -w /src
NODE_RUN := $(DOCKER_RUN) -e CI=1 $(NODE_IMAGE)

.PHONY: help check-no-html dev-image go test test-go test-sync test-canvas fmt tidy canvas build image clean vendor-patchbay demo-up demo-down demo-logs e2e-isolated

help: ## list targets
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "%-16s %s\n", $$1, $$2}'

$(CACHE):
	mkdir -p $(CACHE)/go-build $(CACHE)/go-mod $(CACHE)/npm

dev-image: | $(CACHE) ## build the Go toolchain image if missing
	@docker image inspect $(DEV_IMAGE) >/dev/null 2>&1 || docker build -q -t $(DEV_IMAGE) -f docker/dev.Dockerfile docker >/dev/null

go: dev-image ## run a go command, e.g. make go ARGS="mod tidy"
	$(DOCKER_RUN) $(DEV_IMAGE) go $(ARGS)

test: check-no-html test-go test-sync test-canvas ## all tests

check-no-html: | $(CACHE) ## user text is never rendered as HTML (scripts/check-no-html.mjs)
	$(NODE_RUN) node scripts/check-no-html.mjs

test-go: dev-image ## go vet + go test -race; narrow with PKG=./internal/auth/...
	$(DOCKER_RUN) $(DEV_IMAGE) sh -c 'go vet $(PKG) && go test -race -count=1 $(PKG)'

test-sync: | $(CACHE) ## node tests for the sync sidecar
	$(NODE_RUN) sh -c 'cd sync && npm ci --no-audit --no-fund && npm test'

test-canvas: | $(CACHE) ## node tests for the canvas
	$(NODE_RUN) sh -c 'cd web/canvas && npm ci --no-audit --no-fund && npm test'

fmt: dev-image ## gofmt -s -w
	$(DOCKER_RUN) $(DEV_IMAGE) gofmt -s -w .

tidy: dev-image ## go mod tidy
	$(DOCKER_RUN) $(DEV_IMAGE) go mod tidy

canvas: | $(CACHE) ## bundle the canvas into internal/web/static/canvas
	$(NODE_RUN) sh -c 'cd web/canvas && npm ci --no-audit --no-fund && node build.mjs'

build: canvas dev-image ## canvas bundle, then the binaries into bin/
	$(DOCKER_RUN) -e CGO_ENABLED=0 $(DEV_IMAGE) go build -trimpath -o bin/ ./cmd/...

image: ## build the runtime images (IMAGE=loom:dev SYNC_IMAGE=loom-sync:dev)
	docker build -q --build-arg COMMIT=$$(git rev-parse --short HEAD 2>/dev/null || echo unknown) -t $(IMAGE) . >/dev/null
	docker build -q -t $(SYNC_IMAGE) -f sync/Dockerfile . >/dev/null

clean: ## remove build output
	rm -rf bin

vendor-patchbay: ## re-vendor the Patchbay kit: KIT=<clone> REF=<commit> [DIST=<build dir>]
	KIT="$(KIT)" REF="$(REF)" DIST="$(DIST)" bash scripts/vendor-patchbay.sh

# DEMO_HOST is the address the demo binds to (loopback by default); DEMO_NAME is
# its public name. sslip.io resolves 127-0-0-1.sslip.io to 127.0.0.1.
DEMO_HOST ?= 127.0.0.1
DEMO_NAME ?= $(subst .,-,$(DEMO_HOST)).sslip.io
DEMO_ENV  := DEMO_HOST=$(DEMO_HOST) DEMO_NAME=$(DEMO_NAME) DEMO_UID=$(shell id -u) DEMO_GID=$(shell id -g) DEMO_IMAGE=$(IMAGE) DEMO_SYNC_IMAGE=$(SYNC_IMAGE)
DEMO      := $(DEMO_ENV) docker compose -f deploy/demo/compose.yml

demo-up: image ## run the local demo at https://127-0-0-1.sslip.io:8443 (the only published port)
	@mkdir -p .demo/data .demo/caddy/data .demo/caddy/config
	@test -f .demo/loom.env || { umask 077; sync_secret=$$(head -c 48 /dev/urandom | base64 -w0); \
	  printf 'LOOM_SECRET_KEY=%s\nLOOM_SYNC_SECRET=%s\n' "$$(head -c 48 /dev/urandom | base64 -w0)" "$$sync_secret" > .demo/loom.env; \
	  printf 'LOOM_SYNC_SECRET=%s\n' "$$sync_secret" > .demo/sync.env; }
	$(DEMO) up -d --wait --force-recreate
	@echo "demo: https://$(DEMO_NAME):8443"
	@echo "first user: printf '%s\n' PASSWORD | $(DEMO) exec -T loom loom-server admin create-user --username demo --email demo@demo.invalid --admin --password-stdin"

demo-down: ## stop the local demo (keeps .demo/ state)
	$(DEMO) down

demo-logs: ## follow the demo logs
	$(DEMO) logs -f loom sync

PW_IMAGE := mcr.microsoft.com/playwright:v1.65.1-noble
E2E_PROJECT := loom-e2e-$(shell echo $(CURDIR) | sha256sum | cut -c1-8)

test/e2e/node_modules: test/e2e/package-lock.json
	$(NODE_RUN) sh -c 'cd test/e2e && npm ci --no-audit --no-fund --ignore-scripts'
	@touch $@

# ARGS go to the main Playwright project (e.g. ARGS=specs/skeleton.spec.mjs). The
# restart-and-persist phase runs only for a full run. See deploy/e2e/run.sh.
e2e-isolated: test/e2e/node_modules ## Playwright against a private stack (no published ports; safe in parallel worktrees)
	$(MAKE) image IMAGE=loom:$(E2E_PROJECT) SYNC_IMAGE=loom-sync:$(E2E_PROJECT)
	E2E_PROJECT=$(E2E_PROJECT) E2E_IMAGE=loom:$(E2E_PROJECT) E2E_SYNC_IMAGE=loom-sync:$(E2E_PROJECT) PW_IMAGE=$(PW_IMAGE) E2E_ARGS="$(ARGS)" bash deploy/e2e/run.sh
