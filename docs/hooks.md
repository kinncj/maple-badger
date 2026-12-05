# Harness hooks

Agents that never call `maple-badger` still reach the badge through their harness's
hooks. Every harness runs `maple-badger hook --from <harness>`. The hook reads the
event JSON from stdin, or from `--payload` for the opencode and pi shims, and
posts a status. With `--gate`, it can also put a permission prompt on the badge.

## Install

```sh
bin/maple-badger hooks install --gate --dry-run   # show what would change
bin/maple-badger hooks install --gate             # wire every detected harness
bin/maple-badger hooks install --for claude       # just one (repeat --for for more)
bin/maple-badger hooks uninstall                  # remove badger's hooks everywhere
```

A harness counts as installed when its config directory exists or its command
is on `PATH`. Install writes the user-level config:

| Harness | File | How |
|---|---|---|
| claude | `~/.claude/settings.json` | merged |
| copilot | `~/.copilot/hooks/badger.json` | badger's own file |
| codex | `~/.codex/hooks.json` | merged; approve with `/hooks` in Codex |
| maple | `~/.config/maple-harness/hooks.json` | merged |
| gemini | `~/.gemini/settings.json` | merged |
| opencode | `~/.config/opencode/plugins/badger.js` | badger's own file |
| pi | `~/.pi/agent/extensions/badger.ts` | badger's own file |

Kiro hooks are per project, so install skips it; use `hooks print --for kiro`.

Run it as often as you like:

- **No duplicates.** Any hook whose command is `<something> hook --from <harness>`
  is badger's. Install removes those and adds the current set, so a new binary
  path or a dropped `--gate` replaces the old entries. Nothing changed means
  `unchanged` and no write.
- **Your config stays.** Other keys, other hooks, key order, and indentation are
  kept. Before changing a file, badger copies it to `<file>.badger.bak`, then
  writes atomically and keeps the file mode. Symlinked configs (dotfile repos)
  are written through the link.
- **It refuses rather than guesses.** A file with comments (JSONC) or invalid
  JSON, or an "own" file that badger did not write, is `skipped` with a reason,
  and the command exits non-zero. Merge `hooks print` output by hand for those.
- `--gate` is declarative: install with it to add the approval hook, without it
  to remove it. Harnesses that can't take approvals from a hook get status only.

## Print

`maple-badger hooks print --for <harness> [--gate]` prints the config for a harness
and writes nothing. Use it for Kiro, project-level configs, or review.

```sh
bin/maple-badger hooks print --for claude --gate      # paste into ~/.claude/settings.json
bin/maple-badger hooks print --for kiro               # per project, under .kiro/hooks
```

## What the badge shows

| Moment | Claude-shaped event | Copilot event | Badge |
|---|---|---|---|
| Session starts | `SessionStart` | `sessionStart` | idle, "Session started" |
| You send a prompt | `UserPromptSubmit`, `BeforeAgent` | `userPromptSubmitted` | working, "Thinking" |
| Tool runs | `PreToolUse`, `BeforeTool` | `preToolUse` | working, "Running Bash" |
| Needs you | `Notification` (permission or question) | `notification` | blocked, the harness message |
| Permission prompt | `PermissionRequest` | `permissionRequest` | blocked, "Wants to run Bash" |
| Turn ends | `Stop`, `AfterAgent`, `AgentEnd` | `agentStop` | done, "Waiting for you" |
| Turn fails | `StopFailure` | `errorOccurred` | blocked, "Error: …" |
| Session ends | `SessionEnd` | `sessionEnd` | done, "Session ended" |

Each harness session gets its own row. The key is `<harness>:<session id>`, and
the label is `<harness> · <project folder>` (override it with `BADGER_AGENT`).
Rows expire 30 minutes after the last event.

Under herdr (`HERDR_PANE_ID` set) or Rex (`REX_SESSION` or `REX_BLOCK` set), the
hook posts no statuses, because the terminal mirror already shows that agent.
Questions and approvals still go through.

## Agent questions on the badge

When an agent asks you a multiple-choice question, the hook puts each question
on the badge with its options plus "Answer at the computer". This needs no
`--gate`.

| Harness | Tool | Hook | How the answer gets back |
|---|---|---|---|
| Claude Code | `AskUserQuestion` | `PermissionRequest` (matched to the tool) | added to the tool input as `answers` |
| Copilot CLI | `ask_user` | `preToolUse` (timeout raised to 600 s) | the call is denied with the answers as the reason, which the agent reads as the tool result |

Copilot's form fields work when they are a choice list (`enum`, `oneOf`,
`anyOf`), a yes/no `boolean`, or an `array` of choices (a multi-select: the
badge ticks several and the answer is the list). Claude's `multiSelect`
questions tick several too, answered as the labels joined with `, `.
A plain free-text `string` field gets canned replies, since the badge can't
type: **Yes** (`"yes"`), **No** (`"no"`) and **Use your judgement** (`"Use your
best judgement and carry on."`). The question is created with `free_text`, so
the setup page also shows a text box; whatever you type there is sent as the
field's value. The terminal takes over when the badge is
offline, nobody answers in time, you choose "Answer at the computer", or any
question is a number, formatted text (a `format` such as `date` or `email`), or
has more than five options.

**Where the question appears**

- **Claude Code:** shows the question in the terminal and on the badge at the same time; whichever you answer first wins.
  - If you answer in the terminal, the `PostToolUse` hook withdraws the badge question.
  - The badge question is also withdrawn when Claude stops the hook or the turn moves on: a new prompt, a stop, or the session ending.
  - It waits on the badge for up to `--ttl` (2 minutes).
- **Copilot CLI:** draws its form only after `preToolUse` returns, and a hook can't type into that form. So the badge gets a **20-second head start**, with its countdown on screen.
  - Then the badge question is withdrawn, and Copilot shows the form in the terminal.
  - "Answer at the computer" hands over at once.
  - Pass `--ttl` on the hook command to change the window.

## Approvals on the badge (`--gate`)

On a permission prompt, the badge asks "Allow Bash: rm -rf build?" and offers
**Allow**, **Deny** and **Ask at the computer**. The answer goes back to the
harness in its own format.

The hook always fails open: the harness shows its normal prompt when any of these is true:
- no badge is connected;
- the companion is down;
- the prompt times out (`--ttl`, default 2m);
- you press "Ask at the computer".

The hook always exits 0, so it never breaks a turn.

| Harness | Status | Approvals | Config |
|---|---|---|---|
| Claude Code | yes | yes (`PermissionRequest`) | `~/.claude/settings.json` |
| Copilot CLI | yes | yes (`permissionRequest`, timeoutSec 600) | `~/.copilot/hooks/*.json`, `.github/hooks/*.json` |
| Kiro | yes | yes (`PermissionRequest`) | `.kiro/hooks/badger.json` |
| Codex | yes | no hook for it | `~/.codex/hooks.json`, approve with `/hooks` |
| Maple Harness | yes | no: `PermissionRequest` is notice-only | `~/.config/maple-harness/hooks.json` |
| Gemini CLI | yes | no | `~/.gemini/settings.json` (timeouts in ms) |
| opencode | yes, via plugin shim | no | `~/.config/opencode/plugins/badger.js` |
| pi | yes, via extension shim | no | `~/.pi/agent/extensions/badger.ts` |

Copilot's default hook timeout is 30 s and fails open, so the gate entry sets
`timeoutSec: 600`. Keep `--ttl` below the harness timeout.

Hook schemas change between harness releases. Check the printed config against
your harness version's docs. For Kiro, Maple, opencode and pi in particular, the
event names come from their current docs and have not been run against every
release.

## Cost

Each event starts a `maple-badger` process and makes one local HTTP call, which takes
a few milliseconds. `PreToolUse` fires on every tool call. Drop it from the
config if you only want start, attention and done.
