# Product

<!-- impeccable:product-schema 1 -->

## Platform

web

## Users

- Primary: the creator, running coding agents (Copilot, Claude) in Herdr terminals with a GitHub
  Universe 2026 badge plugged in over USB.
- Next: coworkers and other Universe badge owners who avoid CLIs and need to set the companion up
  without reading flags.

## Product Purpose

MAPLE Badger (`maple-badger` on the command line) turns the conference badge into a desk companion for coding agents. Agents post status and
multiple-choice questions; the badge shows them and returns the button answer. The config web page
lets a non-CLI user set the companion up, connect agents, and check that the badge works.

Success: a new user goes from "binary running" to "an agent asked my badge a question and got my
answer" without opening a terminal manual.

## Positioning

The answer path is guarded: every badge answer is checked against request ID, version, session and
expiry by the companion before an agent sees it. Herdr is only read, never typed into.

## Operating Context

- `maple-badger serve` runs on the user's Mac or Linux machine, loopback only (127.0.0.1:7341).
- The config page is served by that same process; it is local, single-user, and opened from the
  machine the badge is plugged into.
- Agents run in Herdr panes and call `maple-badger ask` / `maple-badger status` through the badge-companion skill.

## Capabilities and Constraints

Config page v1:
- Settings: badge serial port (auto or a device), Herdr mirror on/off and poll interval, default
  question TTL.
- Set up agents: install the badge-companion skill and badge-liaison agent into a project folder
  (`.github/` and `.claude/`).
- Send a test question or test status to the badge.
- Agents on other machines over Tailscale (opt-in, agent API only, token required). Jira, Teams and Outlook integrations are dropped for now; Herdr,
  Rex, harness hooks and the GitHub mirror cover the agent sources.

The Overview lists waiting questions and can answer them; the companion checks a page answer exactly like a badge answer. Cancelling from the browser is out of v1.

Constraints: single Go binary with embedded assets, no external network or CDN, no build step for
the page. Badge screen is 320x240 with five buttons and no touch.

Undecided: replicated config across hosts; uninstall flow that prompts per data category.

## Brand Commitments

Family resemblance to the creator's other tools: Maple Harness (https://kinncj.github.io/maple-harness/),
Heimdall (https://github.com/kinncj/heimdall) and Polestar OSS (https://polestar-oss.github.io/).
Maple's local setup page is the closest analogue. The product name is MAPLE Badger, and its logo reuses the Maple Harness pixel MAPLE wordmark with a `b · a · d · g · e · r` subtitle; the mark is the pixel M with a lanyard slot. Plain, direct copy; no marketing tone.

## Evidence on Hand

Verified on hardware: USB launch, question shown, button answer returned, expiry, graceful restore,
and a real Copilot agent in Herdr answered via the badge. No users, testimonials or metrics exist;
do not fabricate them.

## Product Principles

1. The companion is the authority; the badge and browser only propose.
2. Local first: nothing leaves the machine unless a transport is explicitly turned on.
3. Every setting has a CLI equivalent; the page never hides what it does.
4. Show what works today and label what is planned; never imply a roadmap item works.

## Accessibility & Inclusion

Keyboard operable, visible focus, WCAG AA contrast in light and dark themes, respects reduced motion.
