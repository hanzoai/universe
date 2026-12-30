# Hanzo Universe: the local stack and the schema. This repository deploys nothing.
SHELL := /usr/bin/env bash
.DEFAULT_GOAL := help

PROFILE ?= ha
# E2E=0 leaves out the suites that boot the stack (CI). LIVE=1 adds the public ones.
E2E ?= 1
LIVE ?=
JS = $$(command -v pnpm || command -v npm)
NOTE = echo "Nothing is deployed from here."; \
	echo "Open: networks.yaml numbers devnet as networkId 3; HIP-0414 has 3 = local, 1337 = dev."

.PHONY: help setup build test cover lint e2e e2e-down up down status logs apps render clean devnet testnet mainnet

##@ Start here
help: ## List the targets
	@awk 'BEGIN { FS = ":.*## " } /^##@ / { printf "\n%s\n", substr($$0, 5) } \
		/^[a-z0-9-]+:.*## / { printf "  %-9s %s\n", $$1, $$2 }' Makefile

setup: ## Check tools, sign-in and module access; print each fix; change nothing
	@missing=0; \
	need() { command -v "$$1" >/dev/null 2>&1 || { echo "[missing] $$1: $$2"; missing=1; }; }; \
	need go "install from https://go.dev/dl"; \
	need git "install from https://git-scm.com/downloads"; \
	need curl "install from https://curl.se/download.html"; \
	need openssl "install from your package manager"; \
	need helm "brew install helm, or https://helm.sh/docs/intro/install"; \
	need npm "install Node 22 from https://nodejs.org"; \
	[[ -d /proc/self ]] || need lsof "install from your package manager"; \
	need hanzo "npm i -g hanzo"; \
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

test: ## Go tests, e2e typecheck, local e2e (E2E=0: schema only; LIVE=1: also public)
	# Settings for your own stack stay out of the launcher test.
	APPS= APP_DIR= CLOUD_BIN= HANZO_CLOUD_DIR= go test -timeout 30m ./...
	@pm="$(JS)"; \
	if [[ -z "$$pm" ]]; then echo "[skip] e2e typecheck and schema: no pnpm or npm (make setup)"; exit 0; fi; \
	set -e; cd e2e; \
	if [[ "$${pm##*/}" == pnpm ]]; then "$$pm" install --no-frozen-lockfile; else "$$pm" install --no-audit --no-fund; fi; \
	"$$pm" run typecheck; \
	[[ "$(E2E)" != 0 ]] || "$$pm" run test:schema
ifneq ($(E2E),0)
	./scripts/local.sh suite
endif
ifeq ($(LIVE),1)
	cd e2e && "$(JS)" run test:live
endif

cover: ## Go coverage, failing below the floor in coverage.floor
	@mkdir -p bin && APPS= APP_DIR= CLOUD_BIN= HANZO_CLOUD_DIR= go test -skip 'LocalLauncher|ModuleAccess' -coverprofile=bin/cover.out ./...
	@go tool cover -func=bin/cover.out | awk -v m=github.com/hanzoai/universe \
		'NR == FNR { if ($$1 == m) floor = $$2; next } \
		/^total:/ { total = $$3 + 0 } \
		END { printf "%s %.1f%% (floor %.1f%%)\n", m, total, floor; exit !(floor > 0 && total >= floor) }' coverage.floor -

e2e: ## Boot, sign up and in, probe apps, kill, recover, stop and clean (its own data)
	@./scripts/local.sh e2e
e2e-down: ## Stop what a cut-off e2e run left; fails if anything is still alive
	@./scripts/local.sh e2e_down

lint: ## Shell syntax, go vet, schema, Helm lint and template
	bash -n scripts/local.sh
	go vet ./...
	go run ./cmd/universe check
	@set -euo pipefail; \
	if ! command -v helm >/dev/null 2>&1; then echo "[skip] helm lint: helm not installed (make setup)"; exit 0; fi; \
	render() { go run ./cmd/universe render --profile "$$1" | helm template "$$2" charts/service -f - "$${@:3}" >/dev/null; }; \
	helm lint charts/service; \
	for f in profiles/*.yaml; do \
		p=$$(basename "$$f" .yaml); \
		for target in all kubernetes native; do render "$$p" "$$p" --set renderTarget=$$target; done; \
		echo "  helm template ok (all/k8s/native): $$p"; \
	done; \
	render ha,distributed,mining,proving,validator,reseller composed; \
	echo "  helm template ok: composed"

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
