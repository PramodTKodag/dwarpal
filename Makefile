# `make check` is the single verify command for humans, agents and CI (ADR 0017).
#
# On a dev machine every tool target re-runs itself inside the dev container (Dockerfile.dev), so
# nothing but Docker is needed on the host. Inside the container, and on CI, the same targets run
# the tools directly. Set DEV_CONTAINER=off to run them directly on the host.
SHELL := bash
.SHELLFLAGS := -eu -o pipefail -c
.DELETE_ON_ERROR:
.SUFFIXES:
.NOTPARALLEL:
MAKEFLAGS += --warn-undefined-variables --no-builtin-rules
.DEFAULT_GOAL := help

GO            ?= go
GOLANGCI_LINT ?= golangci-lint
GOVULNCHECK   ?= govulncheck
GORELEASER    ?= goreleaser
SYFT          ?= syft
ACTIONLINT    ?= actionlint
GITLEAKS      ?= gitleaks
BIN           ?= bin/dwarpal
FUZZTIME      ?= 30s
# PKG is operator input: space-separated package patterns for test, race and fuzz. Each word is
# shell-quoted before it reaches a shell line, so spaces or ';' cannot inject commands. check
# always runs everything (see the override below).
PKG           ?= ./...
PKG_ARGS       = $(foreach p,$(PKG),'$(subst ','\'',$(p))')
PKG_FORWARD    = '$(subst ','\'',$(PKG))'
# MOD is operator input for deps: space-separated module@version words, quoted like PKG. The
# deps recipe accepts only pinned versions (vX.Y.Z or a pseudo-version).
MOD           ?=
MOD_ARGS       = $(foreach m,$(MOD),'$(subst ','\'',$(m))')
MOD_FORWARD    = '$(subst ','\'',$(MOD))'
# In the dev container GOPATH is the image's read-only /go, but go get and go mod tidy write the
# checksum-database cache under GOPATH/pkg/sumdb. Point GOPATH into the cache volume for deps.
DEPS_GOPATH    = $(if $(IN_DEV_CONTAINER),GOPATH=/cache/go)
AIR_TIMEOUT   ?= 60
DOCKER        ?= docker
IMAGE         ?= ghcr.io/pramodtkodag/dwarpal:dev
VERSION       ?= dev
COMMIT        := $(shell git rev-parse HEAD 2>/dev/null)
DATE          := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)

# Dev container. DEV_CONTAINER=auto wraps targets on a dev machine; it does not wrap inside the
# container (IN_DEV_CONTAINER is set by Dockerfile.dev) or on CI (CI is set by the runner).
DEV_CONTAINER   ?= auto
IN_DEV_CONTAINER ?=
CI              ?=
DEV_IMAGE       ?= dwarpal-dev:local
DEV_CACHE       ?= dwarpal-dev-cache
DEV_STAMP       := bin/.dev-image.stamp
DOCKER_RUN_OPTS ?=
CONFIRM         ?=
DEV_UID         := $(shell id -u)
DEV_GID         := $(shell id -g)
DEV_TTY         := $(shell [ -t 0 ] && echo -t)
WRAP            := $(if $(or $(IN_DEV_CONTAINER),$(CI),$(filter off,$(DEV_CONTAINER))),,yes)
DOCKER_RUN      := $(DOCKER) run --rm --init $(DEV_TTY) --user $(DEV_UID):$(DEV_GID) \
	--mount "type=bind,src=$(CURDIR),dst=/work" --mount type=volume,src=$(DEV_CACHE),dst=/cache \
	-w /work $(DOCKER_RUN_OPTS)
CONTAINER_TARGETS := check fmt-check lint test race build vuln fuzz hooks dev-build deps release-check release-snapshot actionlint secrets-scan

.PHONY: help $(CONTAINER_TARGETS) docker-build docker-e2e dev-image dev-shell dev-image-clean dev-cache-clean

## help: list the targets
help:
	@echo "(container) targets run in the dev container. (host) targets use the host docker CLI: they build or manage images and volumes."
	@awk 'match($$0, /^## [a-z0-9-]+: /) { printf "  %-16s %s\n", substr($$0, 4, RLENGTH - 5), substr($$0, RLENGTH + 1) }' $(MAKEFILE_LIST)

ifeq ($(WRAP),yes)

$(CONTAINER_TARGETS): $(DEV_STAMP)
	$(DOCKER_RUN) $(DEV_IMAGE) make $@ FUZZTIME=$(FUZZTIME) AIR_TIMEOUT=$(AIR_TIMEOUT) PKG=$(PKG_FORWARD) MOD=$(MOD_FORWARD)

else

## check: (container) everything CI runs; run before saying "done"; ignores PKG
check: override PKG := ./...
check: fmt-check lint test race build vuln

## fmt-check: (container) fail if any file needs gofmt
fmt-check:
	@out="$$(gofmt -l .)"; if [ -n "$$out" ]; then echo "gofmt needed on:"; echo "$$out"; exit 1; fi

## lint: (container) golangci-lint
lint:
	$(GOLANGCI_LINT) run ./...

## test: (container) the suite as shipped, without cgo (ADR 0004); PKG=./internal/x limits the packages
test:
	CGO_ENABLED=0 $(GO) test -count=1 $(PKG_ARGS)

## race: (container) the race detector needs cgo; only tests use it, release builds never do; PKG=./internal/x limits the packages
race:
	CGO_ENABLED=1 $(GO) test -race -count=1 $(PKG_ARGS)

## build: (container) static binary, no cgo (ADR 0004)
build:
	CGO_ENABLED=0 $(GO) build -trimpath -o $(BIN) ./cmd/dwarpal

## vuln: (container) govulncheck
vuln:
	$(GOVULNCHECK) ./...

## hooks: (container) use the repo's git hooks (commit-msg rejects AI attribution)
hooks:
	git config core.hooksPath .githooks

## fuzz: (container) run every fuzz target for FUZZTIME each (not part of check); PKG=./internal/x limits the packages
fuzz:
	@for pkg in $$($(GO) list $(PKG_ARGS)); do \
		for target in $$($(GO) test -list '^Fuzz' $$pkg | grep '^Fuzz'); do \
			echo "fuzz $$pkg $$target"; \
			CGO_ENABLED=0 $(GO) test $$pkg -run '^$$' -fuzz "^$$target$$" -fuzztime $(FUZZTIME) || exit 1; \
		done; \
	done

## dev-build: (container) run air once from .air.toml; fails unless it builds and prints the version
dev-build:
	log="$$(mktemp)"; trap 'rm -f "$$log"' EXIT; \
	timeout -s INT $(AIR_TIMEOUT) air >"$$log" 2>&1 || [ $$? -eq 124 ]; \
	cat "$$log"; \
	grep -q 'building\.\.\.' "$$log" || { echo "dev-build: air did not report a build"; exit 1; }; \
	grep -q '^dwarpal ' "$$log" || { echo "dev-build: air did not print the dwarpal version line"; exit 1; }

## deps: (container) go get MOD=<module@version ...> then go mod tidy; pinned versions only
deps:
	@for m in $(MOD_ARGS); do \
		[[ "$$m" =~ ^[^-@][^@]*@v[0-9][^@]*$$ ]] || { printf 'deps: %s is not module@version with a pinned version (vX.Y.Z); @latest, branches and bare modules are rejected\n' "$$m" >&2; exit 1; }; \
	done
	@for m in $(MOD_ARGS); do \
		echo "go get $$m"; $(DEPS_GOPATH) CGO_ENABLED=0 $(GO) get "$$m" || exit 1; \
	done
	$(DEPS_GOPATH) CGO_ENABLED=0 $(GO) mod tidy

## release-check: (container) goreleaser check; validates .goreleaser.yaml (not part of check)
release-check:
	$(GORELEASER) check

## release-snapshot: (container) goreleaser snapshot build into dist/: archives, SBOMs, checksums; no publish, sign or announce (not part of check)
release-snapshot:
	$(SYFT) --version
	$(GORELEASER) release --snapshot --clean --skip=publish,sign,announce

## actionlint: (container) lint .github/workflows/*.yml (not part of check)
actionlint:
	$(ACTIONLINT) .github/workflows/*.yml

## secrets-scan: (container) gitleaks over the full git history; redacted output; not part of check
secrets-scan:
	$(GITLEAKS) git --no-banner --redact --log-opts="--all" .

endif

## dev-image: (host) build the dev image when Dockerfile.dev changed
dev-image: $(DEV_STAMP)

$(DEV_STAMP): Dockerfile.dev
	$(DOCKER) build -f Dockerfile.dev -t $(DEV_IMAGE) .
	mkdir -p $(@D)
	touch $@

## dev-shell: (container) interactive bash in the dev container
dev-shell: $(DEV_STAMP)
	$(DOCKER_RUN) -i $(DEV_IMAGE) bash

## dev-image-clean: (host) remove the dev image and its stamp
dev-image-clean:
	$(DOCKER) image rm -f $(DEV_IMAGE)
	rm -f $(DEV_STAMP)

## dev-cache-clean: (host) delete the Go cache volume; destructive, needs CONFIRM=yes
dev-cache-clean:
	@[ "$(CONFIRM)" = yes ] || { echo "dev-cache-clean deletes the volume $(DEV_CACHE); rerun with CONFIRM=yes"; exit 1; }
	$(DOCKER) volume rm -f $(DEV_CACHE)

## docker-build: (host) the one image used locally, in CI and for release
docker-build:
	$(DOCKER) build --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) --build-arg DATE=$(DATE) -t $(IMAGE) .

## docker-e2e: (host) run the image with Compose over TLS, ingest the shared fixture, check health and rows
docker-e2e: docker-build
	DWARPAL_IMAGE=$(IMAGE) sh .github/scripts/docker-e2e.sh
