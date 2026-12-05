# Protocols

## Companion HTTP API (v1)

Base `http://127.0.0.1:7341`. All `/v1` routes require `Authorization: Bearer <token>`.
Clients read `$BADGER_HOME/{endpoint,token}` or `BADGER_URL` / `BADGER_TOKEN`.

With `tailnet_enabled` (`serve --tailnet`) the companion also listens on this machine's Tailscale
address (100.64.0.0/10 or fd7a:115c:a1e0::/48), same port. That listener serves only `/healthz`,
`/v1/health`, `/v1/requests*` and `/v1/status`, requires the bearer token (no browser sessions),
and skips the loopback Host check. Settings, pairing, muting and the setup page stay loopback-only.

| Method | Path | Purpose |
|---|---|---|
| GET | `/healthz` | Liveness, no auth |
| GET | `/v1/health` | `{ok, pending, badge:{transport, connected, device?}}`; `device` is the latest desk reading: `{battery, charging, dnd, light, backlight, mem_free_kb, at}` |
| POST | `/v1/requests` | Create question `{session_id, agent, herdr_pane?, question, choices[2-6], multi?, ttl_seconds}`; `multi: true` lets the answer pick several; `free_text: true` also accepts a typed answer (`text`) |
| GET | `/v1/requests` | Pending questions |
| GET / PATCH | `/v1/requests/{id}` | Read / update (bumps version) |
| GET | `/v1/requests/{id}/wait?timeout=0-120` | Long-poll until finished |
| POST | `/v1/requests/{id}/answer` | `{session_id, version, choice_index, by}`, or `choice_indexes: [..]` (one or more, no repeats; several only when `multi`). The answer then carries `choice_indexes` and `choice` joins the labels with `, `. Or `text` (1-2000 bytes) on a `free_text` request: the answer has `text`, `choice` repeats it and `choice_index` is -1. The badge never sends text; the setup page does |
| POST | `/v1/requests/{id}/cancel` | Cancel |
| POST / GET | `/v1/status` | Post / list agent statuses (hidden ones left out) |
| GET | `/v1/muted` | `{muted:[{scope, label}], hidden, parked}`: muted scopes, statuses hidden now, and how many of those are snoozed or dismissed |
| DELETE | `/v1/muted/{scope}` | Unmute a scope, e.g. `repo:web` or `agent:claude` |
| POST | `/v1/unpark` | Clear every snooze and dismissal; mutes stay. `{restored}` |
| GET / PUT | `/v1/service` | Start at login: `{supported, enabled, running, this_process, path, log}`; PUT `{enabled}` changes only the next login (writes or removes the launchd agent / systemd user unit) and never stops or starts this process. Loopback only |
| POST | `/v1/triage` | `{key, action}` with action `snooze`, `dismiss` or `mute`: the badge's item actions from the setup page. `{status, scope}`; 404 when the item is no longer listed |

Answer checks, in order: session mismatch `409`, expired `410`, already answered `409`,
changed/superseded/version mismatch `409`, invalid choice `422`. One pending question per session;
a new one supersedes the old.

Limits: question <= 280 chars, choice <= 40 chars, TTL 5 s to 1 h (default 5 min), body <= 16 KB,
unknown fields rejected.

## Badge wire protocol (v1)

Newline-delimited JSON over the transport.

Host to badge:

```json
{"t":"sync","seq":12,"reqs":[{"id":"r1","v":1,"s":"herdr:w1:p2","a":"copilot","q":"Deploy?","c":["Yes","No"],"ttl":118,"tot":120}],"ag":[{"a":"web#412","st":"blocked","tx":"Review for @mona: Move cache","src":"github","id":"9f2c41d0","k":"pr","o":1,"ag":180,"mu":"repo web"}],"lt":"all"}
{"t":"res","id":"r1","ok":true,"why":""}
{"t":"res","id":"9f2c41d0","ok":true,"act":"snooze"}
```

`sync` is sent on change and every 3 s; max 5 requests, 8 agents, text truncated to 60 chars.
Agents arrive sorted needs-you (`blocked`), working, done, then the rest; `src` is where the status came from (`herdr`, `rex`, `github` or `api`).
Each item also carries `id` (a short handle for `act`), `k` (`pr` for pull requests, left out for agents),
`o` (1 when it can be opened on the computer), `ag` (seconds since it entered its current state) and
`mu` (what muting it silences: `repo <name>` for pull requests, `agent <name>` otherwise).
A top-level `mu` lists current mutes as `{"id","l"}` (up to 64, the Hidden view scrolls; left out when none), so the badge can lift them.
A top-level `pk` counts snoozed and dismissed items (left out when 0), so the badge can bring them back.
The badge shows "offline" if no sync arrives for 8 s.

`lt` is the case-light mode (`all`, `questions`, `off`; setting `lights`, flag `--lights`). `dl` says whether the lights keep running while the badge is face-down (setting `dnd_lights`, flag `--dnd-lights`, default true).
The four case LEDs are white, independently PWM-dimmed (no RGB; see badger/home hardware/README.md). Patterns, highest priority first:

| State | Pattern | Modes |
|---|---|---|
| Answer accepted | two quick flashes | all, questions |
| Question waiting | slow pulse, all four | all, questions |
| Question in last 20% of its time | fast blink | all, questions |
| Link lost (was synced) | one light, short blink every 1.5 s | all |
| Agent blocked, no question | chase around the four lights | all |
| An agent finished or a PR went green | one pass across the four lights | all |
| Anything else | off | |

A request with `"m":1` is multi-select: the badge shows tick boxes and a Send row. Missing `m` means one choice.

Badge to host (prefixed `@B ` to separate from REPL noise; `c` is the choice index; a multi-select answer adds
`cs`, every ticked index, and the companion uses `cs` when present):

```json
@B {"t":"hello","v":1,"dnd":false,"bl":80,"b":64,"ch":false,"lx":220}
@B {"t":"ans","id":"r1","v":1,"s":"herdr:w1:p2","c":0}
@B {"t":"ans","id":"r2","v":1,"s":"claude:abc","c":0,"cs":[0,2]}
@B {"t":"act","id":"9f2c41d0","a":"snooze"}
@B {"t":"ping","mf":7482016,"dnd":false,"bl":80,"b":64,"ch":false,"lx":220}
```

`act` runs an item action from the detail view (or `unmute` / `unpark` from the badge's hidden list); `a` is one of:

| Action | Effect |
|---|---|
| `open` | Opens the item's http(s) link on the computer (`open` on macOS, `xdg-open` on Linux) |
| `snooze` | Hides the item for 1 hour |
| `dismiss` | Hides the item until its state or text changes |
| `mute` | Hides every item in its scope (`mu`) until unmuted; saved in `muted.json` |
| `unmute` | Lifts a mute; `id` is the mute's `id` from the sync's top-level `mu` list |
| `unpark` | Brings back every snoozed and dismissed item; `id` is `~pk`; mutes stay |

The reply is a `res` with `act` set; `why` is `gone` when the item has already left.
Snoozes and dismissals are saved in `parked.json` and survive restarts (dismissals of items not seen for 30 days are forgotten); questions are never hidden.

`hello` and `ping` carry desk readings; each field is left out when its sensor is unavailable:

| Field | Meaning |
|---|---|
| `b` | battery, percent |
| `ch` | charging |
| `dnd` | do not disturb: the badge has been face down for 1 s |
| `lx` | ambient light reading (about 200-300 in a lit room) |
| `bl` | current backlight level |

Desk behaviour on the badge:

- Face down (accelerometer z above +11500, 16384 = 1 g), held for 1 s: the badge enters do not disturb. The screen shows a moon and the number of waiting questions, the backlight goes to minimum and buttons are ignored. The case lights keep signalling unless `dnd_lights` is off. Turning it face up for 0.3 s resumes, with a "Welcome back" notice. A `ping` goes out right away on each change.
- Room light dims the backlight down to 30% of the level set in the badge menu in a dark room (reading 16 or below), full at 160 and above. Leaving the app restores the menu level.
- Case lights scale with room light too, down to 20% in a dark room.
- The header shows battery level. The Desk page shows battery, light, backlight, tilt, face-down state and free memory.

Badge screen (Maple dark palette, same family as the setup page):

| Page | Shows | Buttons |
|---|---|---|
| Question (one per waiting question) | agent, time left, question, choices; the maple hairline under the header drains as time runs out and turns red in the last 20% | UP/DOWN choose, SELECT send |
| Now | a headline (questions waiting, agents needing you, or working count), a tally by state, and up to 8 agents, five visible at a time | UP/DOWN pick, SELECT shows the agent's status text and source |
| Desk | desk readings | |

On start the MAPLE wordmark from the setup page turns twice around its vertical axis like a sign (projected one column at a time; the back reads mirrored and dimmer, and a floor shadow narrows as it turns), settles face-on and types in "b · a · d · g · e · r": about 2.3 s, any button skips it, and the link keeps connecting underneath. Motion is short and functional: selection bars glide between rows (about 200 ms), toasts rise from the bottom edge and sink when they end, the headline count ticks to its new value, and dots for items that need you breathe. Opening a page snaps; nothing flies in from another screen.

The badge compares each sync with the last one. When an item newly needs you it shows "X needs you" (or "N need you"); when one finishes it shows "X finished", or "X ready to merge" for a PR. Needing you beats finishing. Nothing is announced on the first sync, while face-down, while you are acting, or within 1.5 s of your own action.

LEFT/RIGHT move along the pages in that order; marks at the bottom right show where you are (maple marks are questions). A new question jumps to its page unless you are on another question.

`ping` is sent every 5 s as a liveness signal. The badge runs a garbage collection first, so `mf` is the free heap after collection; it should stay flat. The companion logs it every 5 minutes and warns below 1 MB. The heap is about 8 MB of PSRAM.

If a frame raises an error, the app keeps running, shows a short notice and saves the first traceback of the run to `/state/maple_badger_error.txt` (up to 1.5 KB). The next `hello` carries it as `err`, the companion logs it as a warning, and the badge deletes the file.

Host lines over 32 KB are dropped on the badge. A sync is a few KB.

`GET /v1/badge` returns cached badge info, because reading it pauses and relaunches the badge app. The companion reads it once when the USB port opens, before launching the app, and clears it when another badge job runs. Add `?refresh=1` to read the badge again.

A Python traceback on the stream is treated as a badge crash and triggers reconnect with backoff.

After any reconnect (a reset, an unplug, or a job such as `maple-badger badge install` that drops the badge off USB), the companion waits until the USB port has stayed present for 8 s before launching the app. An install resets the badge twice about 10 s apart, and an app launched while the firmware is still booting can draw once and then stop updating the screen while it keeps answering pings. The first launch when `serve` starts is immediate.

Each app launch soft-resets the interpreter in the raw REPL first (Ctrl-D, as mpremote does). Ctrl-C only interrupts, so an app the badge started on its own, such as the menu copy after a reboot, would otherwise leave callbacks, timers and display state behind. A raw-REPL soft reset skips `main.py`, so the menu does not start again; if the badge does not return to the raw prompt, the companion interrupts again and launches without the reset. The app also turns off async display updates at start, because the menu turns them on and only turns them off when it exits normally.
