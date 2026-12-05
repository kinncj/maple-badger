SHELL := /bin/bash
.DEFAULT_GOAL := help

BIN       := bin/maple-badger
PKG       := ./app/companion/cmd/maple-badger
# Bluetooth helper; badger finds it in the same directory.
BLE_BIN   := bin/maple-badger-ble
BLE_PKG   := ./app/companion/cmd/maple-badger-ble
# Semver. Releases pass the tag (v1.2.3 -> 1.2.3); local builds describe the checkout, e.g. 0.1.0-3-gabc1234.
VERSION   ?= $(shell git describe --tags --match 'v[0-9]*' --dirty 2>/dev/null | sed 's/^v//' || true)
VERSION   := $(or $(VERSION),0.0.0-dev)
LDFLAGS   := -s -w -X main.version=$(VERSION)
BADGE_APP := app/badge/companion/__init__.py
PREFIX    ?= $(HOME)/.local
# Project directory to receive the agent skill and agent (project-scoped, not global).
DEST      ?=

.PHONY: help
help: ## List targets
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN{FS=":.*?## "}{printf "  \033[36m%-18s\033[0m %s\n", $$1, $$2}'

.PHONY: build
build: ## Build the companion and its Bluetooth helper into bin/
	go build -trimpath -ldflags '$(LDFLAGS)' -o $(BIN) $(PKG)
	go build -trimpath -ldflags '$(LDFLAGS)' -o $(BLE_BIN) $(BLE_PKG)

# os/arch/cgo. macOS needs cgo (CoreBluetooth), so its builds only work on a Mac.
LINUX_TARGETS  := linux/amd64/0 linux/arm64/0
DARWIN_TARGETS := darwin/arm64/1 darwin/amd64/1

define cross
	@set -e; for t in $(1); do \
	  IFS=/ read -r os arch cgo <<< "$$t"; out=dist/$$os-$$arch; mkdir -p $$out; \
	  for p in $(PKG) $(BLE_PKG); do \
	    echo "build $$out/$$(basename $$p)"; \
	    GOOS=$$os GOARCH=$$arch CGO_ENABLED=$$cgo go build -trimpath -ldflags '$(LDFLAGS)' -o $$out/$$(basename $$p) $$p; \
	  done; \
	done
endef

.PHONY: dist
dist: dist-linux dist-darwin ## Cross-build release binaries into dist/<os>-<arch>/ (macOS arm64/amd64 needs a Mac; Linux arm64/amd64)

.PHONY: dist-linux
dist-linux: ## Cross-build the Linux binaries (works on any OS)
	$(call cross,$(LINUX_TARGETS))

.PHONY: dist-darwin
dist-darwin: ## Cross-build the macOS binaries (run on a Mac: cgo)
	$(call cross,$(DARWIN_TARGETS))

.PHONY: package
package: ## Archive each dist/<os>-<arch>/ into dist/maple-badger_<version>_<os>_<arch>.tar.gz and write checksums
	@set -e; cd dist; for d in */; do d=$${d%/}; \
	  a=maple-badger_$(VERSION)_$${d/-/_}.tar.gz; echo "pack dist/$$a"; \
	  extra=; case $$d in linux-*) cp ../infra/udev/70-badger-badge.rules $$d/; extra=70-badger-badge.rules;; esac; \
	  tar -czf $$a -C $$d maple-badger maple-badger-ble $$extra; \
	done; \
	if command -v sha256sum >/dev/null; then sha256sum maple-badger_*.tar.gz; else shasum -a 256 maple-badger_*.tar.gz; fi > checksums.txt

.PHONY: lint
lint: ## Static checks: go vet, gofmt, badge app syntax
	go vet ./...
	@test -z "$$(gofmt -l app tests)" || (gofmt -l app tests; echo "gofmt needed"; exit 1)
	python3 -c "import ast,sys; ast.parse(open('$(BADGE_APP)').read(), '$(BADGE_APP)')"
	python3 app/badge/tools/assets.py --check

.PHONY: badge-assets
badge-assets: ## Regenerate the badge logo table and menu icon.png from ui/static/*.svg (needs Pillow)
	@test -x .cache/sim-venv/bin/python || (python3 -m venv .cache/sim-venv && .cache/sim-venv/bin/pip install -q pillow)
	.cache/sim-venv/bin/python app/badge/tools/assets.py

.PHONY: badge-preview
badge-preview: ## Render every badge screen to .cache/badge-preview.png and check them (needs Pillow; set BADGER_SIM_FONT to Mona Sans)
	@test -x .cache/sim-venv/bin/python || (python3 -m venv .cache/sim-venv && .cache/sim-venv/bin/pip install -q pillow)
	.cache/sim-venv/bin/python tests/badge-sim/sim.py $(BADGE_APP) .cache/badge-preview.png

.PHONY: site
site: ## Build the website (landing page, docs, live demo) into _site/; fetches the pinned badge simulator
	python3 -I app/site/tools/build.py --out _site

.PHONY: site-check
site-check: ## Build the website without the simulator download, checking every page, link and image
	python3 -I app/site/tools/build.py --out .cache/site-check --no-simulator

.PHONY: site-serve
site-serve: site ## Build the website and serve it on http://127.0.0.1:8000/
	cd _site && python3 -m http.server 8000 --bind 127.0.0.1

.PHONY: site-shots
site-shots: site ## Retake the docs' badge screenshots from the live demo (needs Node, playwright-core and Chromium)
	NODE_PATH="$${NODE_PATH:-$$(npm root -g)}" node app/site/tools/shots.cjs _site app/site/img/docs

.PHONY: test-unit
test-unit: ## Unit tests (store, API, Herdr and Rex mirrors)
	go test -race -count=1 ./app/...

.PHONY: test-integration
test-integration: ## Agent -> API -> badge protocol -> answer, with a simulated badge
	go test -race -count=1 ./tests/...

.PHONY: test
test: test-unit test-integration ## All automated tests

.PHONY: ci
ci: lint test build ## What CI runs

.PHONY: vuln
vuln: ## Check dependencies and the standard library for known vulnerabilities (govulncheck)
	go run golang.org/x/vuln/cmd/govulncheck@latest ./...

.PHONY: shellcheck
shellcheck: ## Lint the install script
	shellcheck infra/install.sh

.PHONY: run
run: build ## Run the companion with the badge, Herdr and Rex mirrors, and open the setup page
	$(BIN) serve

.PHONY: run-headless
run-headless: build ## Run the companion without a badge (API only)
	$(BIN) serve --port none

.PHONY: install
install: build ## Install both binaries to $(PREFIX)/bin
	install -d $(PREFIX)/bin
	install -m 0755 $(BIN) $(PREFIX)/bin/maple-badger
	install -m 0755 $(BLE_BIN) $(PREFIX)/bin/maple-badger-ble

.PHONY: install-skills
install-skills: ## Copy skill + agent into a project: make install-skills DEST=/path/to/project
	@test -n "$(DEST)" || (echo "set DEST=/path/to/project"; exit 1)
	install -d $(DEST)/.github/skills/badge-companion $(DEST)/.github/agents $(DEST)/.claude/skills/badge-companion $(DEST)/.claude/agents
	install -m 0644 app/skills/badge-companion/SKILL.md $(DEST)/.github/skills/badge-companion/SKILL.md
	install -m 0644 app/skills/badge-companion/SKILL.md $(DEST)/.claude/skills/badge-companion/SKILL.md
	install -m 0644 app/agents/badge-liaison.agent.md $(DEST)/.github/agents/badge-liaison.agent.md
	install -m 0644 app/agents/badge-liaison.agent.md $(DEST)/.claude/agents/badge-liaison.md

.PHONY: clean
clean: ## Remove build outputs
	rm -rf bin dist
