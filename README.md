# MAPLE Badger

<img src="app/companion/ui/static/logo.svg" alt="MAPLE Badger" width="320">

MAPLE Badger (`maple-badger`) is a desk companion for the [Badger](https://badger.github.io/), the GitHub Universe 2026
badge. Coding agents (Copilot, Claude) post status and
multiple-choice questions; the badge shows them and returns the button answer. Agents that don't
call `maple-badger` still show up: the companion mirrors agents running in Herdr panes and Rex terminals.

| Component | Path | Language |
|---|---|---|
| Companion host + CLI (`maple-badger`) | `app/companion` | Go, single binary |
| Badge app ("Maple Badger") | `app/badge/companion` | MicroPython, embedded in the binary |
| Agent skill + agent | `app/skills`, `app/agents` | Markdown |
| Tests | `tests/` | Go |
| Website: landing page, user docs, live demo | `app/site`, `docs/public` | HTML, Markdown, Python build |
| Docs / ADRs | `docs/` | Markdown |
| Packaging, install script, service templates | `infra/`, `.github/workflows` | Shell, YAML |

## Install

From a release (macOS and Linux, amd64 and arm64). Installs `maple-badger` and `maple-badger-ble` to
`~/.local/bin`, checks the archive's SHA-256, and never uses sudo:

```sh
curl -fsSL https://raw.githubusercontent.com/kinncj/maple-badger/main/infra/install.sh | sh
sh infra/install.sh --version v0.1.0 --prefix ~/.local   # a specific release, from a checkout
```

If the repository is private, sign in with `gh auth login` first; the script then downloads with `gh`.
On Linux it also copies the udev rule to `~/.local/share/maple-badger/` and prints the `sudo cp` that
lets you open the badge without joining `dialout`. From source: `make install` (same place).

New here? The step-by-step tutorials walk through everything in order, udev rule and start-at-login included:
[Linux](https://kinncj.github.io/maple-badger/docs/setup-linux.html) and
[macOS](https://kinncj.github.io/maple-badger/docs/setup-macos.html).

## Quickstart

The best experience is agents running in [Herdr](https://github.com/herdrdev/herdr) panes plus `maple-badger hooks install`:
Herdr shows every agent on the badge with no setup, and the hooks bring their questions and approvals to the buttons.

```sh
make build                 # bin/maple-badger
make run                   # maple-badger serve: API on 127.0.0.1:7341, badge, Herdr + Rex mirrors; opens the setup page on macOS
```

In another terminal (or from an agent):

```sh
bin/maple-badger status --state working --text "Running tests"
bin/maple-badger ask -q "Deploy to staging?" -c Yes -c No --ttl 2m   # prints the choice; exit 0
```

`ask` exit codes: `0` answered, `2` expired, `3` cancelled/superseded, `1` error.

The setup page (`bin/maple-badger ui` signs you in) has an Overview of the agents and questions the badge
is showing, plus short pages for the badge, wireless, agents, harness hooks and projects. Press
`⌘K` or `/` to find any setting. See [DESIGN.md](DESIGN.md).

Hook any agent harness (Claude Code, Copilot CLI, Codex, Kiro, Maple Harness, Gemini, opencode, pi)
so its sessions show up even if the agent never calls `maple-badger`. Add `--gate` to answer permission
prompts on the badge. See [docs/hooks.md](docs/hooks.md).

```sh
bin/maple-badger hooks install --gate   # every detected harness; safe to re-run
```

Give an agent the skill:

```sh
make install-skills DEST=/path/to/project   # .github/{skills,agents} and .claude/{skills,agents}
```

Agents on another machine (a dev box, a server, a second laptop) can reach the badge over
Tailscale. Turn on "Agents on another machine" on the setup page's harness page, or run
`maple-badger serve --tailnet`. The companion then also listens on this computer's Tailscale address,
serving only the agent API with the token; the setup page stays local. On the other machine:

```sh
export BADGER_URL=http://100.x.y.z:7341          # shown on the setup page
export BADGER_TOKEN=$(cat token-copied-from-the-badge-computer)
maple-badger status --state working --text "Hello from the dev box"
```

To remove MAPLE Badger, stop `maple-badger serve`, then:

```sh
bin/maple-badger uninstall --dry-run   # list what would go: hooks in every harness config, ~/.config/badger
bin/maple-badger uninstall             # asks first; --yes to skip, --keep-hooks / --keep-data to narrow
```

Other harness settings are left as they were. It prints what it leaves in place: project skills, the badge app and the binary.

## Website and docs

The site at <https://kinncj.github.io/maple-badger/> has the user docs and a live demo: the real badge app
running in the browser on the badge simulator, fed by a pretend companion (ADR 0003).

- `make site` builds it into `_site/` (it fetches the pinned simulator into `.cache/simulator`); `make site-serve`
  also serves it on `http://127.0.0.1:8000/`.
- `make site-check` builds without the simulator and fails on any broken link, anchor or image. CI runs it.
- User docs are `docs/public/*.md`, listed in `docs/public/_nav.json`. The badge screenshots in them come from the
  demo: `make site-shots` (needs Node, `playwright-core` and Chromium).
- `.github/workflows/pages.yml` publishes `main` on every push, and the release workflow runs it after each release
  so the site announces the new version. It needs Settings > Pages > Source: GitHub Actions.

## Make targets

`make help` lists them. CI runs `make ci` (lint, unit, integration, build). `make dist-linux` cross-builds
the Linux binaries anywhere; `make dist-darwin` builds the macOS ones and needs a Mac (cgo for CoreBluetooth).
`make package` turns `dist/` into release archives plus `checksums.txt`. `make vuln` runs govulncheck and
`make shellcheck` lints the install script.

## CI and releases

GitHub Actions (`.github/workflows`):

- `ci.yml`, on pushes to `main` and pull requests: `make ci` on Ubuntu and macOS (with Pillow, so the
  icon check runs too), the platform's cross-build, `make badge-preview` (the sheet is uploaded as an
  artifact), ShellCheck on the install script, and govulncheck.
- `release.yml`, on a `v*` tag: runs CI, builds Linux on Ubuntu and macOS on a Mac runner, packages,
  attests build provenance, and publishes a GitHub release with the archives, `checksums.txt` and
  `install.sh`.

Versions are [semver](https://semver.org/). To release: `git tag v0.1.0 && git push origin v0.1.0` (a tag like
`v0.2.0-rc.1` publishes a pre-release; anything that is not `vMAJOR.MINOR.PATCH` is refused). The version printed by
`maple-badger version` is the tag without the `v`. Dependabot keeps Go modules and actions current.

`make badge-preview` renders every badge screen on your computer (Pillow, in a local venv) to
`.cache/badge-preview.png` and fails if a check breaks: the reply timeout, a scrolling Hidden list with 12 mutes,
and the selection glide. Set `BADGER_SIM_FONT` to a Mona Sans `.ttf` to match the badge font.

`make badge-assets` regenerates the badge's copy of the brand from `app/companion/ui/static`: the MAPLE wordmark
table in the badge app (from `logo.svg`) and the 48×48 menu `icon.png` (from `mark.svg`). `make lint` fails if either
is stale.

The setup page's "Install on badge" writes `icon.png` next to the app. The badge's stock menu draws only its built-in
icons, so Maple Badger keeps the default icon until the menu is patched with badger/home's
[`patch_menu_icons.py`](https://github.com/badger/home/blob/main/.github/skills/hyb26-skill/references/menu-icons.md).
That edits a system file, so badger does not do it for you.

## Status

| Area | State |
|---|---|
| USB transport, request API, badge UI, Herdr status mirror | Working, verified on hardware |
| Rex status mirror (agent CLIs and OSC 7501 statuses) | Working, verified against a live Rex server |
| Harness hooks (`maple-badger hook`, `maple-badger hooks install`) | Working; Claude Code and Copilot CLI verified live, including questions answered on the badge |
| Wi-Fi and BLE transports, pairing, desk sensing | Working, verified on hardware |
| Setup page, uninstall (`maple-badger uninstall`) | Working |
| Run at login (`maple-badger service install`, or Badge > Start at login on the setup page: launchd / systemd user unit) | Working; tested with recorded and fake service managers, not yet on a real login |
| Tailscale: agents on other machines (`--tailnet`, off by default) | Working in tests; live tailnet check pending |
| GitHub mirror (review requests, your PRs' checks; `--github`, off by default) | Working |
| Item actions on the badge (open on computer, snooze, dismiss, mute, unmute, show again; saved across restarts) | Working; dismiss and mute verified on hardware |
| Answer questions and triage items (snooze, dismiss, mute) from the setup page Overview | Working; same checks as the badge |
| Multi-select questions (tick boxes on the badge and page) and free-text questions (canned replies on the badge, a text box on the page) | Working; verified on a real badge over USB with Claude-style and Copilot-style questions |
| CI, releases, install script (`infra/install.sh`) | Written; install script tested against a local release, workflows lint clean but not yet run on GitHub |
| Website, user docs and live demo (`make site`, GitHub Pages) | Built and link-checked locally; Pages not yet enabled |
| Signed / notarized macOS build | Not started |
| Jira, Teams, Outlook | Dropped for now |

See [docs/architecture.md](docs/architecture.md), [docs/protocol.md](docs/protocol.md) and
[docs/adr](docs/adr).

## License

Copyright (C) 2026 Kinn Coelho Juliao <kinncj@protonmail.com>.

MAPLE Badger is free software under the [GNU Affero General Public License v3.0](LICENSE). The website's live demo
hosts the badge simulator from [badger.github.io](https://badger.github.io/) under its own MIT licence, shipped
alongside it.
