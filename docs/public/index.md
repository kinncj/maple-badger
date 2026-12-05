# Overview

MAPLE Badger turns the [Badger](https://badger.github.io/), the GitHub Universe 2026 badge, into a desk companion
for your coding agents. Agents post what
they are doing and ask you multiple-choice questions; the badge shows them, and the button you press goes back to the
agent that asked. Pull requests that need you show up too.

It comes in two parts:

- **The companion**, `maple-badger`: a small program on your computer. It collects statuses and questions from your
  agents, keeps them honest (every answer is checked against the question it answers), and talks to the badge over
  USB, Bluetooth or Wi-Fi. Its setup page is where you change settings.
- **The badge app**, *Maple Badger*: the app the companion puts in the badge's menu. It draws the questions and your
  agents, reads the buttons, and lights the case LEDs when something needs you.

<!-- toc -->

## In plain words

- **Your agents keep working; you glance at the badge.** It shows who is working, who is stuck and who is done, and
  it lights up when a question is waiting.
- **Answer from across the room.** Up and down to choose, Select to send. If you would rather answer at the
  keyboard, every question has "Answer at the computer".
- **Nothing to wire up per agent.** One command adds hooks to Claude Code, Copilot CLI, Codex, Gemini, opencode, pi
  and Maple Harness, so their sessions appear on their own.
- **Everything stays on your computer.** The companion listens on `127.0.0.1` only, and the wireless link to the
  badge is encrypted with a key made when you pair.
- **Try it first.** [The live demo](../../app/site/try/index.html) runs the real badge app in your browser.

> [!TIP] The best experience: Herdr plus hooks
> Run your agents in [Herdr](https://github.com/herdrdev/herdr) panes and run `maple-badger hooks install`.
> Herdr puts every agent on the badge as soon as it starts, with nothing to set up, and the hooks bring their
> questions and approvals to the buttons. Under Herdr the hooks leave statuses to Herdr, so nothing shows twice.

## Start here

The quickest way is the step-by-step tutorial for [Linux](setup-linux.md) or [macOS](setup-macos.md): install, USB
access, start at login, the badge app, your agents and a test question, in order. Or go page by page:

<!-- steps -->
1. [Install](install.md) the companion.
2. Follow [Your first badge](getting-started.md): start the companion, put the app on the badge, and ask a test
   question.
3. [Connect your agents](agents.md) so their sessions and questions reach the badge.
4. Unplug: [Bluetooth and Wi-Fi](wireless.md).

## Popular pages

<!-- cards -->
- [Using the badge](badge.md): Every screen, every button, and what the lights mean.
- [The setup page](setup-page.md): Watch what the badge shows, change settings, pair and test.
- [Connect your agents](agents.md): Hooks, the agent skill, Herdr, Rex, GitHub and agents on other machines.
- [Commands](commands.md): Every `maple-badger` command and flag.
- [Troubleshooting](troubleshooting.md): The usual problems and their fixes.
