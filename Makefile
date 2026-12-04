SHELL := /usr/bin/env bash
.PHONY: up down status e2e lint helm-check

CLOUD_URL ?= http://127.0.0.1:8080
HANZOD_URL ?= http://127.0.0.1:3690
APP_URL ?= http://127.0.0.1:3000

up:
	./scripts/local-up.sh

down:
	./scripts/local-down.sh

status:
	@echo "== Hanzo Universe (OSS) local status =="
	@for pidfile in .hanzo/run/*.pid; do \
		[ -e "$$pidfile" ] || continue; \
		name=$$(basename "$$pidfile" .pid); \
		pid=$$(cat "$$pidfile"); \
		if kill -0 "$$pid" 2>/dev/null; then \
			echo "  [up]   $$name (pid $$pid)"; \
		else \
			echo "  [down] $$name (stale pid $$pid)"; \
		fi; \
	done
	@curl --noproxy '*' -fsS "$(CLOUD_URL)/healthz" >/dev/null 2>&1 \
		&& echo "  [ok]   cloud  $(CLOUD_URL)/healthz" \
		|| echo "  [off]  cloud  $(CLOUD_URL)/healthz"
	@curl --noproxy '*' -fsS "$(HANZOD_URL)/healthz" >/dev/null 2>&1 \
		&& echo "  [ok]   hanzod $(HANZOD_URL)/healthz" \
		|| echo "  [off]  hanzod $(HANZOD_URL)/healthz"
	@curl --noproxy '*' -fsS "$(APP_URL)/" >/dev/null 2>&1 \
		&& echo "  [ok]   app    $(APP_URL)/" \
		|| echo "  [off]  app    $(APP_URL)/"

e2e:
	./scripts/local-e2e.sh

lint:
	@for f in scripts/*.sh; do bash -n "$$f"; done
	@python3 -c 'import glob, yaml; [list(yaml.safe_load_all(open(f))) for f in ["universe.yaml", "hanzo.yml", "charts/app/Chart.yaml", "charts/app/values.yaml"] + sorted(glob.glob("values/*/*.yaml"))]; print("yaml ok")'
	@! grep -rnE "hanzo[-]inc/|s[k]-[A-Za-z0-9]{20,}|gh[po]_[A-Za-z0-9]{20,}|[:]latest|[-]zap|[Pp]lay[w]right" universe.yaml Makefile hanzo.yml scripts charts values e2e/tests e2e/package.json README.md
	@echo "lint ok"

helm-check:
	helm lint charts/app
	@for f in values/local/*.yaml values/ha/*.yaml; do \
		rel=$$(basename "$$f" .yaml); \
		helm template "$$rel" charts/app -f "$$f" >/dev/null; \
		echo "  helm template ok: $$f"; \
	done
