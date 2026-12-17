SHELL := /usr/bin/env bash
PROFILE ?= ha
.PHONY: up down status apps check render e2e e2e-live lint helm-check

up:
	./scripts/local.sh up

down:
	./scripts/local.sh down

status:
	./scripts/local.sh status

apps:
	./scripts/local.sh apps

check:
	@for f in scripts/*.sh; do bash -n "$$f"; done
	go vet ./...
	go test -v ./...
	go run ./cmd/universe check
	@if command -v helm >/dev/null 2>&1; then $(MAKE) helm-check; fi

render:
	@go run ./cmd/universe render --profile "$(PROFILE)"

lint: check

helm-check:
	helm lint charts/service
	@for f in profiles/*.yaml; do \
		rel=$$(basename "$$f" .yaml); \
		go run ./cmd/universe render --profile "$$rel" | helm template "$$rel" charts/service -f - >/dev/null; \
		go run ./cmd/universe render --profile "$$rel" | helm template "$$rel" charts/service -f - --set renderTarget=kubernetes >/dev/null; \
		go run ./cmd/universe render --profile "$$rel" | helm template "$$rel" charts/service -f - --set renderTarget=native >/dev/null; \
		echo "  helm template ok (all/k8s/native): $$rel"; \
	done
	@go run ./cmd/universe render --profile ha,distributed,mining,proving,validator,reseller | helm template composed charts/service -f - >/dev/null
	@echo "  helm template ok: composed (ha,distributed,mining,proving,validator,reseller)"

e2e:
	./scripts/local.sh e2e

e2e-live:
	cd e2e && pnpm run test:live
