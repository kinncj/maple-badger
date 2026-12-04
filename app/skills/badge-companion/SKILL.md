---
name: badge-companion
description: Ask the user a multiple-choice question on their physical badge, or post your current status to it, via the local `maple-badger` companion. Use when you need a quick human decision (2-6 short options) and the user may be away from the keyboard, or to show progress (working/blocked/done) on the badge.
---

# Badge companion

The user wears a badge connected to a local companion (`maple-badger serve`). You can
put a short question on it and get their button press back, or show your status.

## Check it is available

```bash
maple-badger health
```

`"badge":{"connected":true}` means questions will show on the badge. If the
command fails, the companion is not running: fall back to asking in chat.

## Ask a question (blocks until answered)

```bash
maple-badger ask -q "Run the full integration suite or only unit tests?" \
  -c "Full suite" -c "Unit only" -c "Skip tests" --ttl 3m --agent copilot
```

- stdout: the chosen option text, exactly as you passed it.
- Exit codes: `0` answered, `2` expired (no answer in time), `3` cancelled or
  superseded, `1` error (companion down, invalid input).
- Use `--json` to get the full request (id, version, answer, who answered).

Rules:
- 2-6 choices, each at most 40 characters; question at most 280 characters.
  Write for a 320x240 screen: lead with the decision, no markdown.
- One open question per session: asking again replaces your previous question.
- Never use the badge to approve destructive, security-sensitive, or
  irreversible actions (deletes, force-pushes, deploys, credential changes,
  spending). Ask those in the terminal.
- On exit code 2 or 3, do not assume an answer. Continue with the safest
  option or ask in chat.
- Pick a `--ttl` that matches how long you can wait (default 5m, max 1h).

## Post status

```bash
maple-badger status --state working --text "Refactoring auth module (3/7 files)"
maple-badger status --state blocked --text "Need DB credentials"
maple-badger status --state done --text "PR ready for review"
```

States: `working`, `blocked`, `idle`, `done`. Keep text under 60 characters.
Update at meaningful transitions, not on every step.

## Identity

The session defaults to `$BADGER_SESSION`, then `herdr:$HERDR_PANE_ID` when
running inside Herdr. Set `--agent` (or `BADGER_AGENT`) to a short label such
as `copilot` or `claude` so the user knows who is asking.

If the harness already runs `maple-badger hook` (see `docs/hooks.md` in the badger
repo), the badge tracks start, tool use and turn end for you. Post a status
only for progress worth reading.
