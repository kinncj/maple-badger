# Commands

Everything `maple-badger` does, by command. `maple-badger --help` prints the same list, and each command takes
`--help` for its flags.

<!-- toc -->

## Run the companion

| Command | What it does |
| --- | --- |
| `maple-badger serve` | Start the companion: the API on `127.0.0.1:7341`, the badge on USB, Bluetooth or Wi-Fi, and the mirrors |
| `maple-badger ui` | Open the setup page, signed in. `--print` prints the one-time link instead |
| `maple-badger health` | Is the companion up, how many questions wait, and how the badge is connected |
| `maple-badger version` | The version |

### `serve` flags

Flags override the saved [settings](settings.md) for that run and are not saved.

| Flag | Default | Meaning |
| --- | --- | --- |
| `--addr` | `127.0.0.1:7341` | Where the API listens. Loopback only |
| `--port` | `auto` | The badge's USB port: `auto`, `none`, or a device path |
| `--herdr` | `true` | Mirror Herdr agents |
| `--rex` | `true` | Mirror agents in Rex terminals |
| `--herdr-interval` | `2s` | How often to look at Herdr and Rex |
| `--github` | `false` | Mirror pull requests that need you, through the `gh` CLI |
| `--ttl` | `5m` | How long a question stays open when the agent gives no `--ttl` |
| `--lights` | `all` | Case lights: `all`, `questions` or `off` |
| `--dnd-lights` | `true` | Keep the case lights on while the badge is face down |
| `--tailnet` | `false` | Also serve the agent API on this computer's Tailscale address |
| `--open` | `false` | Open the setup page when it starts |
| `-v` | | Debug logging |

### Start at login

| Command | What it does |
| --- | --- |
| `maple-badger service install` | Start the companion now and at every login (launchd on macOS, a systemd user service on Linux). `--dry-run` prints the file instead |
| `maple-badger service status` | Whether it is installed and running, and where its log is; `--json` for scripts |
| `maple-badger service restart` | Restart it, after updating `maple-badger`, or start it again after a stop |
| `maple-badger service stop` | Stop it for now; it starts again at the next login |
| `maple-badger service uninstall` | Stop it and remove it |
| `maple-badger service udev` | Print the Linux udev rule for the badge's USB port |

`maple-badger stop` stops whichever companion is running: the login service (through launchd or systemd, so it isn't
restarted) or a `maple-badger serve` you started in a terminal.

See [Start at login](start-at-login.md).

## Ask and report

| Command | What it does |
| --- | --- |
| `maple-badger ask -q Q -c A -c B` | Ask a question with 2 to 6 choices and wait for the answer. Add `--multi` to allow several picks (they print as `A, B`), and `--text` to also accept a typed answer from the setup page |
| `maple-badger status --state S --text T` | Post a status: `working`, `blocked`, `idle` or `done` |
| `maple-badger list` | Waiting questions; `--all` includes finished ones |
| `maple-badger answer ID N` | Answer question `ID` with choice `N` (from 0). `ID 0,2` ticks several on a multi-select question; `ID --text "..."` types an answer to a free-text one |
| `maple-badger cancel ID` | Withdraw a question |

`ask` and `status` take `--agent NAME` (the label on the badge) and `--session ID`. The session defaults to
`$BADGER_SESSION`, then the Herdr pane. One open question per session: a new one replaces the old.

`ask` also takes:

| Flag | Meaning |
| --- | --- |
| `--ttl 3m` | How long it stays answerable, 5 seconds to 1 hour |
| `--no-wait` | Print the question's id and return at once |
| `--json` | Print the whole finished question as JSON |

Exit codes: `0` answered (the choice is on stdout), `2` expired, `3` cancelled or replaced, `1` error.

## The badge

| Command | What it does |
| --- | --- |
| `maple-badger badge` | Pairing state of the badge on USB and of every paired badge |
| `maple-badger badge install` | Put *Maple Badger* in the badge menu (badge on USB) |
| `maple-badger pair --ble` / `--wifi` | Pair the badge on USB for wireless use. `--wifi-ssid NAME` sets its network; the password comes from `$BADGER_WIFI_PASSWORD` or a prompt |
| `maple-badger unpair` | Forget the badge on USB, here and on the badge; `--id ID` for one that is not plugged in |

## Agents

| Command | What it does |
| --- | --- |
| `maple-badger hooks install` | Add hooks to every harness found. `--for H` (repeatable) picks harnesses, `--gate` adds approvals, `--dry-run` shows the changes |
| `maple-badger hooks uninstall` | Remove the hooks, leaving everything else |
| `maple-badger hooks print --for H` | Print the hook config to merge by hand |
| `maple-badger hook --from H` | What the hooks run: reads one harness event on stdin. Not for typing |
| `maple-badger install-skills DIR` | Copy the agent skill and agent file into a project |

Harness names: `claude`, `copilot`, `codex`, `kiro`, `maple`, `gemini`, `opencode`, `pi`.

## Remove

| Command | What it does |
| --- | --- |
| `maple-badger uninstall` | Remove the login service, the hooks in every harness and the data in `~/.config/badger`. Stop a `serve` you started by hand first |

`--dry-run` shows what would go, `--yes` skips the question, `--keep-hooks` and `--keep-data` narrow it.

## Environment

| Variable | Meaning |
| --- | --- |
| `BADGER_HOME` | The state folder, instead of `~/.config/badger` |
| `BADGER_URL`, `BADGER_TOKEN` | Reach a companion on another machine (see [agents on another machine](agents.md#agents-on-another-machine)) |
| `BADGER_SESSION` | The session for `ask` and `status` |
| `BADGER_AGENT` | The label hooks use for this session |
| `BADGER_WIFI_PASSWORD` | Wi-Fi password for `pair --wifi-ssid` |
