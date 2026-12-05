# Connect your agents

There are three ways an agent reaches the badge, and you can use all of them at once:

- **Hooks** in the agent's harness report every session (thinking, running a tool, waiting for you, done) and put the
  agent's own multiple-choice questions on the badge. The agent does nothing.
- **The skill** teaches an agent to call `maple-badger ask` and `maple-badger status` itself.
- **Mirrors** watch places your agents already run (Herdr, Rex) and GitHub, read-only.

<!-- toc -->

> [!TIP] The best experience: Herdr plus hooks
> Run your agents in [Herdr](https://github.com/herdrdev/herdr) panes and run `maple-badger hooks install`.
> Herdr puts every agent on the badge as soon as it starts, with nothing to set up, and the hooks bring their
> questions and approvals to the buttons. Under Herdr the hooks leave statuses to Herdr, so nothing shows twice.

## In plain words

- **Run `maple-badger hooks install` once.** It finds Claude Code, Copilot CLI, Codex, Gemini, opencode, pi and Maple
  Harness and adds the hooks. Safe to run again.
- **Add `--gate`** to also answer permission prompts ("Allow Bash: rm -rf build?") on the badge.
- **Herdr and Rex** are watched by default; **GitHub** is off until you turn it on.
- **Agents on another machine** reach the badge over Tailscale, if you allow it.

## Hooks

```sh
maple-badger hooks install --dry-run     # show what would change
maple-badger hooks install               # every harness it finds
maple-badger hooks install --gate        # also approvals on the badge
maple-badger hooks install --for claude  # just one; repeat --for for more
maple-badger hooks uninstall             # remove them everywhere
```

A harness counts as present when its config folder exists or its command is on your `PATH`.

| Harness | File | How |
| --- | --- | --- |
| Claude Code | `~/.claude/settings.json` | merged |
| Copilot CLI | `~/.copilot/hooks/badger.json` | its own file |
| Codex | `~/.codex/hooks.json` | merged; approve with `/hooks` in Codex |
| Maple Harness | `~/.config/maple-harness/hooks.json` | merged |
| Gemini CLI | `~/.gemini/settings.json` | merged |
| opencode | `~/.config/opencode/plugins/badger.js` | its own file |
| pi | `~/.pi/agent/extensions/badger.ts` | its own file |
| Kiro | per project, under `.kiro/hooks` | use `maple-badger hooks print --for kiro` |

Installing is careful with your files:

- **No duplicates.** Running it again replaces its own entries, so a moved binary or a dropped `--gate` is updated.
- **Your config stays.** Other keys and hooks, their order and indentation are kept. It saves `<file>.badger.bak`
  first and writes atomically.
- **It refuses rather than guesses.** A file with comments or invalid JSON is skipped with a reason; merge the output
  of `maple-badger hooks print --for <harness>` by hand.

### What the badge shows

| Moment | Badge |
| --- | --- |
| Session starts | idle, "Session started" |
| You send a prompt | working, "Thinking" |
| A tool runs | working, "Running Bash" |
| The agent needs you | blocked, with the harness's message |
| Turn ends | done, "Waiting for you" |
| Turn fails | blocked, "Error: …" |

Each session gets its own row, labelled `<harness> · <project folder>`; set `BADGER_AGENT` to name it yourself. Rows
disappear 30 minutes after their last event.

### Agent questions

When Claude Code (`AskUserQuestion`) or Copilot CLI (`ask_user`) asks you a multiple-choice question, it goes to the
badge too, with **Answer at the computer** added.

- **Claude Code** shows the question in the terminal and on the badge at once; whichever you answer first wins.
- **Copilot CLI** gives the badge a 20-second head start, then shows its form in the terminal.

When the question lets you pick several (Claude's multi-select, Copilot's list fields), the badge shows tick boxes:
**SELECT** ticks or unticks the highlighted choice, and the **Send** row at the bottom sends every tick. The setup
page works the same way: press the choices, then **Send**.

A question that wants typed text (Copilot's free-text fields) gets three replies the badge can send: **Yes**, **No**
and **Use your judgement**, which tells the agent to decide and carry on. To say something else, type it in the box
under the question on the setup page's Overview (from your phone too, if you use Tailscale), or pick **Answer at the
computer** to type it in the terminal. Questions that want a number, a date or another formatted value, or that have more than five options,
stay in the terminal.

### Approvals (`--gate`)

With `--gate`, a permission prompt becomes a badge question with **Allow**, **Deny** and **Ask at the computer**. The
hook always fails open: if no badge is connected, the companion is down, nobody answers within two minutes, or you
choose **Ask at the computer**, the harness asks as usual.

> [!WARNING]
> Approving on the badge is convenient, not careful. Keep destructive and security-sensitive actions for the
> keyboard, where you can read the whole command.

## The agent skill

The skill tells an agent when and how to use the badge: check it is there, ask a short question, post progress.

```sh
maple-badger install-skills /path/to/project
```

That copies the skill to `.github/skills/badge-companion/` and `.claude/skills/badge-companion/`, and the
*badge-liaison* agent to `.github/agents/` and `.claude/agents/`. The **Add to a project** page does the same.

An agent then runs, for example:

```sh
maple-badger ask -q "Run the full suite or only unit tests?" -c "Full suite" -c "Unit only" --ttl 3m --agent copilot
maple-badger status --state working --text "Refactoring auth (3/7 files)"
```

One open question per session: a new one replaces the old. The session is `$BADGER_SESSION`, else the Herdr pane.

## Herdr and Rex

The companion watches the terminals your agents run in, read-only, every two seconds:

- **Herdr:** `herdr agent list`, one row per agent pane.
- **Rex:** every terminal block whose foreground program is a known agent CLI (copilot, claude, codex, gemini, …) or
  that reports a status.

Both are on by default. Turn them off on the **Agents** page, or with `--herdr=false` and `--rex=false`. Under Herdr
or Rex, hooks post no statuses (the mirror already shows that agent) but still send questions and approvals.

## GitHub

Turn on **GitHub** on the **Agents** page (or `serve --github`) to see pull requests that need you:

- reviews requested from you;
- your own open pull requests whose checks fail, have changes requested, are still running, or are ready to merge.

It uses the GitHub CLI's existing sign-in (`gh auth login`), checks once a minute, and never stores a token or
changes anything on GitHub. On the badge, **Open on computer** opens the pull request in your browser.

## Agents on another machine

Agents on a dev box, a server or a second laptop can reach the badge over [Tailscale](https://tailscale.com/). Turn on
**Agents on another machine** on the **Connect a harness** page, or run `maple-badger serve --tailnet`. The companion then also
listens on this computer's Tailscale address, for the agent API only and only with the token; the setup page stays
local.

On the other machine:

```sh
export BADGER_URL=http://100.x.y.z:7341       # shown on the Connect a harness page
export BADGER_TOKEN=...                       # copy ~/.config/badger/token from the badge computer
maple-badger status --state working --text "Hello from the dev box"
```

Hooks and `maple-badger ask` there use those two variables automatically.
