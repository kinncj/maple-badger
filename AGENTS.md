# AGENTS.md

Guidance for coding agents working in this repository. Read this first, then `README.md` for usage,
`docs/architecture.md` and `docs/protocol.md` for how the pieces talk, and `PRODUCT.md` / `DESIGN.md`
before touching any UI.

## What this is

MAPLE Badger (`maple-badger`) is a desk companion for the GitHub Universe 2026 badge (RP2350, 320×240,
MicroPython). Coding agents and GitHub pull requests post statuses and multiple-choice questions; the
badge shows them and returns the button answer. Users also triage items (snooze, dismiss, mute) on the
badge or on the setup page.

| Piece | Path | Language |
|---|---|---|
| Companion host + CLI (`maple-badger`) | `app/companion/cmd/maple-badger`, `app/companion/core/*` | Go, single binary |
| Bluetooth helper (`maple-badger-ble`) | `app/companion/cmd/maple-badger-ble` | Go |
| Setup page (served at `127.0.0.1:7341/ui/`) | `app/companion/ui/static` | Plain HTML/CSS/JS, embedded |
| Badge app "Maple Badger" | `app/badge/companion/__init__.py` | MicroPython, embedded via `app/badge/embed.go` |
| Badge asset generator | `app/badge/tools/assets.py` | Python (Pillow) |
| Agent skill + agent | `app/skills/badge-companion`, `app/agents` | Markdown |
| Website: landing page, live demo, site build | `app/site` (`tools/build.py`, `try/`) | HTML/CSS/JS, Python (stdlib) |
| User docs (published on the site) | `docs/public` (`_nav.json` lists every page) | Markdown |
| Login service templates, udev rule | `infra/` | launchd / systemd / udev |
| Tests | `tests/integration` (Go), `tests/badge-sim` (Python simulator) | |
| Docs, ADRs | `docs/` | Markdown |

Go packages under `app/companion/core/` (each has a `// Package` doc comment; read it before editing):

- `requests`: single source of truth for questions and statuses (see ADR 0001).
- `api`: loopback HTTP API (`/v1/...`), bearer token, Host-header check.
- `badge`: bridges the store to the badge over a byte link; app install (`provision.go`).
- `link`, `pairing`, `blebridge`, `bridgectl`: encrypted Wi-Fi / BLE transport and pairing.
- `herdr`, `rex`, `github`: read-only mirrors that turn external agents and PRs into statuses.
- `hooks`: Claude Code / Copilot CLI hook events into statuses and questions.
- `config`: state dir, token, settings, badges, mutes/parked items.
- `service`: launchd/systemd login service (code exists; not yet exposed in the CLI).
- `install`, `tailnet`: skill install; Tailscale address discovery.

## Commands

The Makefile is the interface. CI runs `make ci`; run it before you call anything done.

```sh
make build            # bin/maple-badger, bin/maple-badger-ble
make lint             # go vet, gofmt, badge app syntax, badge asset staleness check
make test             # unit + integration (simulated badge)
make ci               # lint + test + build
make badge-preview    # render every badge screen to .cache/badge-preview.png and run UI checks
make badge-assets     # regenerate the badge logo table and icon.png from ui/static/*.svg
make dist-linux       # cross-build Linux into dist/<os>-<arch>/ (dist-darwin needs a Mac; dist = both)
make package          # dist/ -> release archives + checksums.txt
make vuln             # govulncheck
make shellcheck       # lint infra/install.sh
make site             # build the website into _site/ (fetches the pinned badge simulator)
make site-check       # build it without the simulator; fails on broken links, anchors or images
make site-serve       # build and serve on 127.0.0.1:8000
make site-shots       # retake the docs' badge screenshots from the live demo (Node + playwright-core)
make run              # maple-badger serve with badge + Herdr + Rex mirrors
make run-headless     # API only, no badge
```

- CI is GitHub Actions: `.github/workflows/ci.yml` (make ci on Ubuntu + macOS, badge preview,
  shellcheck, govulncheck) and `release.yml` (on `v*` tags). Keep the workflows calling Make targets,
  not inlining build steps.
- `badge-preview` and `badge-assets` create `.cache/sim-venv` with Pillow on first run. Set
  `BADGER_SIM_FONT` to a Mona Sans TTF for faithful text rendering.
- Single Go package: `go test ./app/companion/core/<pkg>/...`.

## Runtime facts

- API: `127.0.0.1:7341` (loopback only). Badge link listener: `:7342`.
- State dir: `$BADGER_HOME`, else `$XDG_CONFIG_HOME/badger`, else `~/.config/badger` (also on macOS).
  Holds `token` (0600), `config.json` (settings), `badges.json` (pairings), `parked.json`
  (snoozed / dismissed / muted items, survives restarts), `ble-bridge.log`.
- The badge enumerates as `/dev/cu.usbmodem*` on macOS.
- The user runs `bin/maple-badger serve` themselves. Changes to Go code or the embedded badge app need a
  restart of `serve`, and badge app changes also need "Install on badge" from the setup page.

## Working on the badge app

- One file, `app/badge/companion/__init__.py`. It redraws the whole screen each frame using only
  `screen.rectangle`, `screen.circle` and `screen.text`; keep it that way (memory and speed).
- Use the existing helpers (`write`, `measure`, `fit`) and colour constants (`ACCENT`, `GREEN`,
  `AMBER`, `RED`, `MUTED`, `FG`, `BG`, `PANEL`, `EDGE`). Don't introduce new colours casually.
- `badge.ticks` is milliseconds. Motion is short and functional (see "Motion" in `docs/protocol.md`).
- The logo table between `# BEGIN LOGO` / `# END LOGO` is generated. Edit the SVGs and run
  `make badge-assets`; `make lint` fails if it is stale.
- Every UI change gets a check and, where visual, a `shot()` in `tests/badge-sim/sim.py`. Run
  `make badge-preview` and look at the sheet before claiming it works.

## Working on the website and user docs

- User docs live in `docs/public/*.md`; every page must be listed in `docs/public/_nav.json`. Write them in plain
  words, with an "In plain words" summary near the top. Internal docs (`docs/architecture.md`, ADRs) are not
  published, and linking to them from `docs/public` fails the build.
- Images are raw HTML `<figure>` with `alt`, `width` and `height`, stored in `app/site/img/docs/` as
  `name-light.png` and `name-dark.png`.
- The live demo (`app/site/try/`) runs the badge app unchanged. Its pretend companion is
  `try/demo_companion.py`; keep it speaking the current wire protocol when that changes. The simulator is not
  committed: `try/simulator.lock.json` pins it (ADR 0003).
- When behaviour users see changes, update the matching `docs/public` page as well as `README.md`.
- Run `make site-check` before calling a docs or site change done.

## Working on the companion

- The request store owns correctness. The badge, setup page and mirrors are untrusted: every answer
  carries id, version and session, and stale/expired/duplicate answers are rejected. Don't bypass it.
- Mirrors (`herdr`, `rex`, `github`) are read-only toward their sources.
- New wire fields: update `docs/protocol.md` and keep the badge app tolerant of missing fields.
- Tests live next to the code (`*_test.go`) and in `tests/integration` for end-to-end flows.

## Conventions

- BusinessRepo layout: `app/`, `infra/`, `tests/`, `docs/`, Makefile. Keep new code inside it; no
  new top-level folders without a reason.
- Go: `gofmt`, `go vet` clean; small packages with a doc comment; standard library first.
- Comments only where the code needs clarification.
- Update `README.md` (status table), `docs/protocol.md` and `docs/architecture.md` when behaviour
  they describe changes. Record significant decisions as a new ADR in `docs/adr/`.
- Never add `Co-Authored-By` (or similar AI attribution) trailers to commits.
- Repo: https://github.com/kinncj/maple-badger (default branch `main`).
- The binaries are `maple-badger` and `maple-badger-ble` (ADR 0002). Internal names stay `badger`:
  the state dir, `BADGER_*` env vars, `Badger.app` and the `dev.badger.companion` bundle ID.

## Don't

- Don't edit files on the badge's system partition (for example the menu at
  `/system/apps/menu/app.py`) or install login services without the user's explicit approval.
- Don't read or print the API token.
- Don't widen the API beyond loopback without an explicit opt-in flag (Tailscale is `--tailnet`, off
  by default).

## Open work

- Start at login: expose `core/service` as `maple-badger service install|uninstall|status` and a setup-page
  switch (the user deferred this).
- Packaging: signed and notarized macOS build (today unsigned; see `infra/README.md`).
- Tailscale agents: verify on a real tailnet (needs a second machine).
- Badge menu icon: `icon.png` is installed, but the stock menu ignores it until patched with
  badger/home's `patch_menu_icons.py` (needs user approval; edits a system file).
