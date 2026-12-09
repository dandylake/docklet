# Docklet build targets. `make dev` runs the Go server and Vite together.
SHELL := /bin/bash
GO ?= go
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null)
DATE ?= $(shell git log -1 --format=%cs 2>/dev/null)
IMAGE ?= docklet
LDFLAGS := -s -w -X docklet/internal/version.Version=$(VERSION) -X docklet/internal/version.Commit=$(COMMIT) -X docklet/internal/version.Date=$(DATE)

.PHONY: dev dev-fake build web test test-go test-web test-docker image clean proxy-test-up proxy-test-down

web/node_modules: web/package.json
	cd web && npm install
	@touch web/node_modules

web: web/node_modules
	cd web && npm run build
	@touch web/dist/.keep

build: web
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags '$(LDFLAGS)' -o bin/docklet ./cmd/docklet

# Go server on :9000 (state in ./.state) plus Vite on :5173 proxying /api to it.
# Open http://localhost:5173.
dev: web/node_modules
	@mkdir -p .state web/dist && touch web/dist/.keep
	@trap 'kill 0' EXIT; \
	DOCKLET_STATE=$${DOCKLET_STATE:-./.state} DOCKLET_ADDR=$${DOCKLET_ADDR:-127.0.0.1:9000} DOCKLET_DEV=1 \
	  $(GO) run ./cmd/docklet & \
	(cd web && npm run dev) & \
	wait

# Same as dev, but against a fake Docker engine seeded with the design boards' sample data,
# with a stand-in docker CLI (cmd/fakedocker-cli) for the Run dialog. Compose files still
# need the real docker CLI on PATH: the stand-in hands it `compose config`.
dev-fake: web/node_modules
	@mkdir -p .state/bin .state/stacks web/dist && touch web/dist/.keep
	$(GO) build -o .state/bin/docker ./cmd/fakedocker-cli
	@# Docklet runs the CLI with its own DOCKER_CONFIG: give it this machine's Compose plugin.
	@mkdir -p .state/docker/cli-plugins; for d in $$HOME/.docker/cli-plugins /usr/local/lib/docker/cli-plugins /usr/libexec/docker/cli-plugins; do \
	  [ -x $$d/docker-compose ] && ln -sf $$d/docker-compose .state/docker/cli-plugins/docker-compose && break; done; true
	@trap 'kill 0' EXIT; \
	$(GO) run ./cmd/fakedocker -socket ./.state/fake-docker.sock -files ./.state/files -stacks ./.state/stacks -registry 127.0.0.1:5099 & \
	sleep 2; \
	PATH=$(CURDIR)/.state/bin:$$PATH DOCKER_HOST=unix://$(CURDIR)/.state/fake-docker.sock DOCKLET_STATE=./.state DOCKLET_ROOTS=files=$(CURDIR)/.state/files DOCKLET_STACKS=$(CURDIR)/.state/stacks DOCKLET_ADDR=127.0.0.1:9000 DOCKLET_DEV=1 \
	DOCKLET_REGISTRY_URL=http://127.0.0.1:5099 DOCKLET_GITHUB_API=http://127.0.0.1:5099 DOCKLET_BACKUPS=$(CURDIR)/.state/backups \
	  $(GO) run ./cmd/docklet & \
	(cd web && npm run dev) & \
	wait

test: test-go test-web

# Fails on Go files gofmt would change, then vets and tests.
test-go:
	@unformatted="$$(gofmt -l $$(git ls-files '*.go'))"; \
	if [ -n "$$unformatted" ]; then echo "Not gofmt-formatted (run gofmt -w on them):"; echo "$$unformatted"; exit 1; fi
	$(GO) vet ./...
	$(GO) test -race ./...

# Container file tests against the local Docker, with throwaway docklet-test-* containers.
test-docker:
	DOCKLET_TEST_DOCKER=1 $(GO) test -count=1 -run RealDocker ./...

test-web: web/node_modules
	cd web && npm run typecheck && npm test

image:
	docker build --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) --build-arg DATE=$(DATE) -t $(IMAGE) .

# Docklet behind Caddy with a 100 MB request cap, at https://localhost:9443 (see deploy/proxy-test).
proxy-test-up:
	docker compose -f deploy/proxy-test/compose.yml up -d

proxy-test-down:
	docker compose -f deploy/proxy-test/compose.yml down -v

# Removes the built binary only; `make web` rebuilds web/dist in place.
clean:
	$(GO) clean
	rm -f bin/docklet
