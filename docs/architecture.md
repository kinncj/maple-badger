# Architecture

```mermaid
flowchart LR
  subgraph Host
    A[Agent in Herdr pane<br/>skill: maple-badger ask/status] -->|HTTP + bearer token<br/>127.0.0.1:7341| API
    H[herdr agent list] -->|read-only poll| M[Herdr mirror]
    M --> S
    R[rex block call<br/>process, program_status] -->|read-only poll| RM[Rex mirror]
    RM --> S
    API[Companion API] --> S[(Request store<br/>source of truth)]
    S --> B[Badge session]
  end
  B <-->|newline JSON<br/>USB serial raw REPL| BA[Badge app<br/>Maple Badger]
```

## Responsibilities

| Unit | Owns | Does not own |
|---|---|---|
| `core/requests` | Request lifecycle, versioning, expiry, single-use answers, statuses | Transport, HTTP |
| `core/api` | Loopback HTTP, auth, error mapping, typed client | Validation rules |
| `core/badge` | Wire protocol, USB launch/restore, reconnect with backoff | Request decisions |
| `core/herdr` | Parsing `herdr agent list` into statuses | Writing to panes |
| `core/rex` | Finding agent CLIs in Rex terminals (foreground process, OSC 7501 status) | Writing to blocks, starting a Rex server |
| `cmd/maple-badger` | CLI and `serve` wiring | Business logic |
| `app/badge/companion` | Rendering, button and touchpad input | Validation (host re-checks every answer) |

## Agent mirrors

Not every agent calls `maple-badger`. The companion also polls the terminals agents run in, read-only,
every `herdr_interval_seconds`:

- **Herdr**: `herdr agent list`. Keys are `herdr:<pane>`.
- **Rex**: for each terminal block in every session, `rex block call process` and
  `program_status`. A block counts as an agent when its foreground process is a known agent CLI
  (copilot, claude, codex, cursor-agent, gemini, grok, kiro-cli, ...; versioned installs are
  matched by path) or when a program reports an OSC 7501 status. The reported state wins
  (`error` shows as blocked); otherwise the agent shows idle with the terminal title. Keys are
  `rex:<block>`. Toggle with `rex_enabled` or `maple-badger serve --rex=false`.

Mirrored statuses are replaced wholesale on each poll and never expire on their own; statuses
posted through the API expire after the status TTL.

## Key decisions

- The companion store is the only authority for questions and answers. Herdr is read-only. See
  [ADR 0001](adr/0001-companion-api-owns-requests.md).
- The badge is untrusted for correctness: every answer carries `id`, version and session, and the
  store rejects stale, expired, duplicate or invalid answers.
- API binds loopback only, checks Host header (DNS rebinding) and requires a bearer token from
  `$BADGER_HOME/token` (0600).
- Dev mode runs the badge app through the raw REPL, so the companion must be running. In this mode the
  firmware's `run()` does not present frames, so the app calls `display.update()` itself at the end of
  each `update()`. The setup page's "Install on badge" also copies the app and its menu icon to
  `/system/apps/maple_badger` in MSC mode, so it starts from the badge menu as "Maple Badger" (the
  stock menu title-cases the folder name on `_`). Install also removes `/system/apps/agent_desk`, the
  folder earlier versions used, when it holds our app.

## Failure modes

| Failure | Effect | Recovery |
|---|---|---|
| Badge unplugged / crashed | Badge shows "offline" after 8 s without sync | Session reconnects with exponential backoff |
| No badge on USB (on Bluetooth or Wi-Fi instead) | Nothing; status reports the wireless link | USB loop checks for a port every 2 s and logs the wait once, at info |
| Wi-Fi toggled on the setup page | Badge reconnects | Link listener moves between loopback and all interfaces, retrying up to 5 s while the old one releases the port |
| Companion killed hard | Badge left in app until reset | Next `serve` relaunches; graceful stop restores the menu |
| Agent exits mid-question | Request stays pending until TTL | TTL (5 s to 1 h); Ctrl-C on `ask` cancels |
| Herdr missing | No mirrored statuses | API statuses still work |
| Rex not running | No Rex statuses; the mirror never starts it (`--autostart=false`) | Picked up on the next poll once Rex runs |

## Transports

Badge links: USB, Wi-Fi and BLE, all done and all using the same session protocol.

Agents on other machines: Tailscale (done, opt-in). The companion is the gateway; the badge stays
on its local link. `serve --tailnet` adds a second HTTP listener bound to this machine's Tailscale
address that serves only the agent API with the bearer token. A supervisor re-checks every 15 s,
so it starts once Tailscale connects and follows address changes. Trust boundary: tailnet ACLs
decide which machines can connect; the token decides which can act.

## Website and live demo

The website (`app/site`, built by `app/site/tools/build.py`, ADR 0003) is static and talks to nothing. Its live demo
runs `app/badge/companion/__init__.py` on the badge simulator (MicroPython in WebAssembly). The page defines
`BADGER_LINK` as `DemoLink` from `try/demo_companion.py`; the badge app calls it and uses the result as its link
(`send`, `tick`, `poll`, `close`, `label`, `waiting`), the same interface as `UsbLink` and the wireless link. The
pretend companion sends `sync` and `res` lines and handles `ans` and `act`, so the app runs its real code paths.

