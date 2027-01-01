# Hanzo Universe: the local stack and the schema. This repository deploys nothing.
SHELL := /usr/bin/env bash
.DEFAULT_GOAL := help

PROFILE ?= ha
TSGO = ./node_modules/@typescript/native-preview-$(shell go env GOOS)-$(subst amd64,x64,$(shell go env GOARCH))/lib/tsgo
# E2E=0 leaves out the suites that boot the stack (CI). LIVE=1 adds the public ones.
E2E ?= 1
LIVE ?=
NOTE = echo "Nothing is deployed from here."; \
	echo "Open: networks.yaml numbers devnet as networkId 3; HIP-0414 has 3 = local, 1337 = dev."

.PHONY: help setup build test cover lint typecheck e2e e2e-modules e2e-down up down status logs apps render clean devnet testnet mainnet

##@ Start here
help: ## List the targets
	@awk 'BEGIN { FS = ":.*## " } /^##@ / { printf "\n%s\n", substr($$0, 5) } \
		/^[a-z0-9-]+:.*## / { printf "  %-12s %s\n", $$1, $$2 }' Makefile

setup: ## Check tools, sign-in and module access; print each fix; change nothing
	@missing=0; \
	need() { command -v "$$1" >/dev/null 2>&1 || { echo "[missing] $$1: $$2"; missing=1; }; }; \
	need go "install from https://go.dev/dl"; \
	need git "install from https://git-scm.com/downloads"; \
	need curl "install from https://curl.se/download.html"; \
	need openssl "install from your package manager"; \
	need helm "brew install helm, or https://helm.sh/docs/intro/install"; \
	need bun "install Bun from https://bun.sh"; \
	[[ -d /proc/self ]] || need lsof "install from your package manager"; \
	need hanzo "install the native Hanzo CLI"; \
	if command -v go >/dev/null 2>&1; then \
		want="go$$(awk '$$1 == "go" { print $$2 }' go.mod)"; \
		have="$$(cd / && GOTOOLCHAIN=local go env GOVERSION)"; \
		if [[ "$$(printf '%s\n%s\n' "$$want" "$$have" | sort -V | head -n 1)" != "$$want" ]]; then \
			case "$$(cd / && go env GOTOOLCHAIN)" in \
				""|local) echo "[missing] $$want (found $$have): install it from https://go.dev/dl"; missing=1 ;; \
				*) echo "[note] found $$have; go fetches $$want on first use" ;; \
			esac; \
		fi; \
	fi; \
	if command -v git >/dev/null 2>&1 && command -v hanzo >/dev/null 2>&1; then ./scripts/local.sh access || missing=1; fi; \
	[[ $$missing == 0 ]] && echo "[ok] ready: make up"

##@ Build and check
build: ## Compile the universe tool and build the stack at the pinned release
	go build -o bin/universe ./cmd/universe
	./scripts/local.sh build

typecheck: ## Check browser tests with the native TypeScript compiler
	cd e2e && bun install --frozen-lockfile --ignore-scripts
	cd e2e && $(TSGO) --noEmit

test: lint typecheck cover ## Check Go, Helm and types once. E2E=0 skips the live stack
ifneq ($(E2E),0)
	./scripts/local.sh suite
endif
ifeq ($(LIVE),1)
	cd e2e && bun run test:live
endif

# Prefer the tool from the native runner. An empty runner builds the pinned
# CLI once, with Go module checksum verification and no installer scripts.
ifeq ($(shell command -v helm),)
cover: bin/helm
bin/helm:
	GOBIN=$(CURDIR)/bin GOWORK=off GOSUMDB=sum.golang.org GONOSUMDB=none go install helm.sh/helm/v3/cmd/helm@v3.16.3
endif

cover: ## Go and Helm checks, with the coverage floor in coverage.floor
	@mkdir -p bin
	PATH="$(CURDIR)/bin:$$PATH" APPS= APP_DIR= CLOUD_BIN= HANZO_CLOUD_DIR= go test -count=1 -timeout 30m -coverprofile=bin/cover.out ./...
	@go tool cover -func=bin/cover.out | awk -v m=github.com/hanzoai/universe \
		'NR == FNR { if ($$1 == m) floor = $$2; next } \
		/^total:/ { total = $$3 + 0 } \
		END { printf "%s %.1f%% (floor %.1f%%)\n", m, total, floor; exit !(floor > 0 && total >= floor) }' coverage.floor -

e2e: ## Boot, sign up and in, probe apps, kill, recover, stop and clean (its own data)
	@./scripts/local.sh e2e
e2e-modules: ## Fetch what make e2e builds from (the step that holds CI's module token)
	@./scripts/local.sh modules
e2e-down: ## Stop what a cut-off e2e run left; fails if anything is still alive
	@./scripts/local.sh e2e_down

lint: ## Static analysis
	bash -n scripts/local.sh
	go vet ./...

##@ Local copy (devnet; NETWORK=testnet for testnet)
up: ## Build the pinned release and start it on this machine
down: ## Stop; accounts do NOT survive yet (saved only on close; upstream fix pending)
status: ## Show what runs here, its revision, network and memory
logs: ## Follow the local logs
apps: ## Probe every app route of the running stack
up down status logs apps:
	@./scripts/local.sh $@

##@ Networks (read-only)
devnet: ## Show what devnet declares and what answers
testnet: ## Show what testnet declares and what answers
devnet testnet:
	@go run ./cmd/universe network $@
	@$(NOTE)

mainnet: ## Show mainnet ids; CONFIRM=mainnet and an admin sign-in show more
	@if [[ "$${CONFIRM:-}" != mainnet ]]; then \
		echo "read-only: prints what mainnet is; this target changes nothing"; \
		go run ./cmd/universe network --ids mainnet && echo "For endpoints and what answers: make mainnet CONFIRM=mainnet (admin sign-in)"; \
	elif hanzo --as admin auth whoami >/dev/null 2>&1; then go run ./cmd/universe network mainnet; \
	else echo "[error] no admin sign-in: run 'hanzo auth login'"; exit 1; fi
	@$(NOTE)

##@ Other
render: ## Print Helm values for PROFILE=<name>[,<name>] (default ha)
	@go run ./cmd/universe render --profile "$(PROFILE)"
clean: ## Remove build output (CONFIRM=data also removes local data)
	@./scripts/local.sh clean
