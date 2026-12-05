# HTTP API

The companion's API is what the CLI, the hooks and the setup page use. Use it to connect anything else.

<!-- toc -->

## Basics

- **Address:** `http://127.0.0.1:7341`. The real address is in `endpoint` in the state folder.
- **Auth:** every `/v1` route needs `Authorization: Bearer <token>`, the contents of the `token` file.
- **Host check:** requests must use a loopback host name, which blocks DNS-rebinding pages in your browser.
- **Bodies:** JSON, at most 16 KB, and unknown fields are refused.

```sh
curl -s -H "Authorization: Bearer $(cat ~/.config/badger/token)" http://127.0.0.1:7341/v1/health
```

## Questions

| Method | Path | Purpose |
| --- | --- | --- |
| POST | `/v1/requests` | Ask: `{session_id, agent, question, choices, multi, free_text, ttl_seconds}`; `multi: true` allows several picks, `free_text: true` also accepts a typed answer |
| GET | `/v1/requests` | Waiting questions |
| GET | `/v1/requests/{id}` | One question, with its state, version and answer |
| PATCH | `/v1/requests/{id}` | Change a waiting question; bumps its version |
| GET | `/v1/requests/{id}/wait?timeout=60` | Wait up to 120 seconds for it to finish |
| POST | `/v1/requests/{id}/answer` | `{session_id, version, choice_index, by}`, or `choice_indexes: [0, 2]` for a multi-select question, or `text` for a free-text one (up to 2000 bytes; the answer has `text` and `choice_index: -1`) |
| POST | `/v1/requests/{id}/cancel` | Withdraw it |

Limits: the question up to 280 characters, 2 to 6 choices of up to 40 characters, a TTL of 5 seconds to 1 hour. A new
question from the same session replaces the waiting one.

An answer is checked in this order, and refused with:

| Status | Why |
| --- | --- |
| `409` | Wrong session |
| `410` | Expired |
| `409` | Already answered, replaced, or the version changed |
| `422` | No such choice |

## Statuses

| Method | Path | Purpose |
| --- | --- | --- |
| POST | `/v1/status` | `{session_id, agent, state, text}`, state `working`, `blocked`, `idle` or `done` |
| GET | `/v1/status` | Every status, without hidden ones |

## Triage

| Method | Path | Purpose |
| --- | --- | --- |
| POST | `/v1/triage` | `{key, action}`: `snooze`, `dismiss` or `mute` |
| GET | `/v1/muted` | Muted scopes, and how many items are hidden |
| DELETE | `/v1/muted/{scope}` | Unmute, e.g. `agent:claude` or `repo:web` |
| POST | `/v1/unpark` | Bring back everything snoozed or dismissed |

## Start at login

Local only: not served over Tailscale.

| Method | Path | Purpose |
| --- | --- | --- |
| GET | `/v1/service` | `{supported, enabled, running, this_process, path, log}` |
| PUT | `/v1/service` | `{enabled}`: install or remove the login service for the next login. Never stops or starts the companion answering |

## Health

| Method | Path | Purpose |
| --- | --- | --- |
| GET | `/healthz` | Is it up. No token needed |
| GET | `/v1/health` | Waiting questions, and the badge's connection and last desk reading (battery, light, face down) |

## Over Tailscale

With `tailnet_enabled`, the same port on this computer's Tailscale address serves `/healthz`, `/v1/health`,
`/v1/requests*` and `/v1/status`, token only. Settings, pairing, triage and the setup page stay on `127.0.0.1`.
