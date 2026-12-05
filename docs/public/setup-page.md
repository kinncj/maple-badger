# The setup page

The companion serves a small setup page at `http://127.0.0.1:7341/ui/`. It shows what the badge is showing and holds
every setting, so you rarely need a flag or a config file.

<!-- toc -->

## In plain words

- **Open it with `maple-badger ui`.** That signs you in with a link that works once, for 15 minutes.
- **Overview** mirrors the badge: agents, waiting questions, and what is hidden. You can answer and triage from here.
- **Every change applies right away,** without restarting `serve`, except the badge's USB port.
- **Press `⌘K` or `/`** to find any setting by name.

## Signing in

The page is on your computer only (`127.0.0.1`), and it still asks you to sign in, so another program in your
browser can't drive it. `maple-badger ui` opens a one-time link; `maple-badger ui --print` prints it instead, for
when the browser is on another screen. `serve` prints one too when it starts.

## The pages

| Page | What it is for |
| --- | --- |
| Overview | What the badge shows right now: agents and pull requests, waiting questions (answer them here), items hidden by snooze, dismiss or mute, and a summary of what is set up |
| Badge | The badge's USB port (auto-detect finds it by its USB ID), **Install on badge**, and **Start at login** |
| Wireless | Pair the badge for Bluetooth and Wi-Fi, see paired badges, forget one. See [Bluetooth and Wi-Fi](wireless.md) |
| Agents | How the badge follows your agents: Herdr, Rex and GitHub, how often to look, how long questions stay open, the case lights, and agents on other machines |
| Connect a harness | Add hooks to Claude Code, Copilot CLI and the others, with or without approvals on the badge |
| Add to a project | Copy the agent skill and agent file into a project |
| Try it | Send a test question or status to the badge |
| Coming next | What works today and what is planned |

Each page shows the equivalent terminal command under **Same thing from a terminal**, so anything you set here can
be scripted.

## Answering and triaging from the Overview

Waiting questions have their choices as buttons. On a multi-select question, press the choices you want, then
**Send**. A question that wants typed text also has a text box: type your answer and press **Send text** (or
Ctrl+Enter), and the agent gets your words instead of a canned reply. A half-typed answer survives the page
refreshing.

An answer from the page goes through the same checks as one from the badge, so a question that changed or expired is
refused, never misapplied.

Agents and pull requests have the badge's actions: snooze for an hour, dismiss until it changes, mute. **Hidden from
the badge** lists your mutes, with **Unmute**, and a **Show again** for everything snoozed or dismissed.

## Where settings live

Settings are saved in `~/.config/badger/config.json` (or `$BADGER_HOME`). Flags you pass to `maple-badger serve`
override them for that run only and are never saved. Every setting is listed in [Settings](settings.md).
