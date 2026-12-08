# Guard file (ADR 0017). `make check` is the single verify command for humans, agents and CI.
GO            ?= go
GOLANGCI_LINT ?= golangci-lint
GOVULNCHECK   ?= govulncheck
BIN           ?= bin/dwarpal
FUZZTIME      ?= 30s
DOCKER        ?= docker
IMAGE         ?= ghcr.io/pramodtkodag/dwarpal:dev
VERSION       ?= dev
COMMIT        ?= $(shell git rev-parse HEAD 2>/dev/null)
DATE          ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)

.PHONY: check fmt-check lint test race build vuln hooks fuzz docker-build docker-e2e

## check: everything CI runs; run before saying "done"
check: fmt-check lint test race build vuln

fmt-check:
	@out="$$(gofmt -l .)"; if [ -n "$$out" ]; then echo "gofmt needed on:"; echo "$$out"; exit 1; fi

lint:
	$(GOLANGCI_LINT) run ./...

## test: the suite as shipped, without cgo (ADR 0004)
test:
	CGO_ENABLED=0 $(GO) test -count=1 ./...

## race: the race detector needs cgo; only tests use it, release builds never do
race:
	CGO_ENABLED=1 $(GO) test -race -count=1 ./...

## build: static binary, no cgo (ADR 0004)
build:
	CGO_ENABLED=0 $(GO) build -trimpath -o $(BIN) ./cmd/dwarpal

vuln:
	$(GOVULNCHECK) ./...

## hooks: use the repo's git hooks (commit-msg rejects AI attribution)
hooks:
	git config core.hooksPath .githooks

## fuzz: run every fuzz target for FUZZTIME each (local only, not part of check)
fuzz:
	@for pkg in $$($(GO) list ./...); do \
		for target in $$($(GO) test -list '^Fuzz' $$pkg | grep '^Fuzz'); do \
			echo "fuzz $$pkg $$target"; \
			CGO_ENABLED=0 $(GO) test $$pkg -run '^$$' -fuzz "^$$target$$" -fuzztime $(FUZZTIME) || exit 1; \
		done; \
	done

## docker-build: the one image used locally, in CI and for release
docker-build:
	$(DOCKER) build --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) --build-arg DATE=$(DATE) -t $(IMAGE) .

## docker-e2e: run the image with Compose over TLS, ingest the shared fixture, check health and rows
docker-e2e: docker-build
	DWARPAL_IMAGE=$(IMAGE) sh .github/scripts/docker-e2e.sh
