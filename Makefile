SHELL := /usr/bin/env bash
.PHONY: up down status apps e2e e2e-live e2e-manifests lint helm-check

up:
	./scripts/local.sh up

down:
	./scripts/local.sh down

status:
	./scripts/local.sh status

# One read on every app: which answer, which refuse (and why), which fail.
apps:
	./scripts/local.sh apps

# Local checks only: they talk to the stack on this machine and read the repo.
e2e:
	./scripts/local.sh e2e

# Checks against the public internet (api, web, id, kms, chain RPC). Opt in.
e2e-live:
	cd e2e && pnpm run test:live

e2e-manifests:
	cd e2e && pnpm run test:manifests

lint:
	@for f in scripts/*.sh; do bash -n "$$f"; done
	@python3 -c 'import glob, yaml; docs = {f: list(yaml.safe_load_all(open(f))) for f in ["universe.yaml", "inventory.yaml", "releases.lock.yaml", "hanzo.yml", "charts/app/Chart.yaml", "charts/app/values.yaml", "charts/hanzo-service/Chart.yaml", "charts/hanzo-service/values.yaml"] + sorted(glob.glob("values/*/*.yaml")) + sorted(glob.glob("profiles/*.yaml"))}; nets = docs["universe.yaml"][0].get("networks", []); assert len(nets) == 9, f"expected 9 canonical networks, got {len(nets)}"; print("yaml ok")'
	@! grep -rnE "hanzo[-]inc/|10[.]0[.]0[.]|s[k]-[A-Za-z0-9]{20,}|gh[po]_[A-Za-z0-9]{20,}|[:]latest|[-]zap|[Pp]lay[w]right|[Pp]uppeteer|[/]api[/]" universe.yaml inventory.yaml releases.lock.yaml Makefile hanzo.yml scripts charts values profiles e2e/tests e2e/package.json README.md
	@echo "lint ok"

helm-check:
	helm lint charts/app
	helm lint charts/hanzo-service
	@for f in values/local/*.yaml values/ha/*.yaml; do \
		rel=$$(basename "$$f" .yaml); \
		helm template "$$rel" charts/app -f "$$f" >/dev/null; \
		echo "  helm template ok: $$f"; \
	done
	@for f in profiles/*.yaml; do \
		rel=$$(basename "$$f" .yaml); \
		helm template "$$rel" charts/hanzo-service -f "$$f" >/dev/null; \
		helm template "$$rel" charts/hanzo-service -f "$$f" --set renderTarget=kubernetes >/dev/null; \
		helm template "$$rel" charts/hanzo-service -f "$$f" --set renderTarget=native >/dev/null; \
		echo "  helm template ok (all/k8s/native): $$f"; \
	done
	@helm template composed charts/hanzo-service -f profiles/ha.yaml -f profiles/distributed.yaml -f profiles/mining.yaml -f profiles/proving.yaml -f profiles/validator.yaml -f profiles/reseller.yaml >/dev/null
	@echo "  helm template ok: composed (ha+distributed+mining+proving+validator+reseller)"
