# ADR 0001: Companion API owns agent requests; Herdr is read-only

## Context

Agents need to ask the badge a question and receive the answer safely. Herdr already tracks agent
panes and can carry metadata and send keystrokes. A spike tested whether Herdr alone could carry
the request/answer flow.

Findings:
- `pane report-metadata` tokens are silently truncated at 80 chars; one JSON payload does not fit.
- `--agent-session-id` is not surfaced in `pane get`.
- `pane send-text` delivered a deliberately stale answer; there is no request ID, version or expiry
  guard.
- A loopback companion prototype correctly returned 410 expired, 409 changed, 422 invalid,
  200 accepted, 409 duplicate.

## Goals / Non-goals

Goals: answers are never applied to the wrong, stale or expired question; agents use one simple
interface regardless of transport. Non-goals: answering real tool-approval dialogs from the badge.

## Proposal

The companion request store is the single source of truth. Agents call `maple-badger ask` / the HTTP API
and receive the answer on stdout. Herdr is used read-only (`herdr agent list`) to mirror agent
status onto the badge.

## Alternatives

| Option | Rejected because |
|---|---|
| Herdr metadata + `send-text` | No freshness guard; truncation; injects keystrokes into agent UI |
| Badge writes directly to panes | Badge becomes trusted; no validation; transport-specific |
| Herdr plugin owning requests | Couples domain logic to Herdr; Rex and non-Herdr agents excluded |

## Trade-offs and Risks

- Agents must call the CLI/skill; prompts shown natively by agents are not mirrored as questions.
- A second process (`maple-badger serve`) must run. Mitigated later by a launchd/systemd unit.
- Loopback + token is sufficient on a single-user host; remote transports need their own auth.

## Impact

All transports (USB, Wi-Fi, BLE, Tailscale) and adapters (Herdr, Rex) feed the same store.

## Decision

Accepted.

## Next Steps

Rex adapter against the same store; remote transport auth design before Wi-Fi/Tailscale.
