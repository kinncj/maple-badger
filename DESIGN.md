# badger setup page: design

The setup page at `http://127.0.0.1:7341/` is served from `app/companion/ui/static/` (embedded in the
binary). Mode: **Operate**. People come here to check what the badge shows and change a setting, then
leave.

## Visual world

Maple Harness family, pinned by `PRODUCT.md`. The page reuses Maple's tokens rather than inventing new
ones: warm paper (`--bg #FAF6F2`), maple accent (`--accent #B23A1B`, dark `#E4572E`), the maple gradient
used only as a 1 px hairline under the top bar and a 36×3 px bar above section headings, system sans,
`ui-monospace` for paths and keys. Light and dark themes follow the OS unless the theme button pins one.

## Page model (Maple 3.1 setup page)

| Piece | Rule |
|---|---|
| Sidebar | Short pages in groups: **Watch** (Overview), **Configure** (Badge, Wireless, Agents, Connect a harness, Add to a project), **Check** (Try it, Coming next). The current page lists its sections under its name. |
| Status strip | Four cells at the top of every page: Badge, Agents, Questions, Watching. Each links to the page that explains it. |
| Page header | `h1`, one sentence, at most one main button. |
| Find anything | `⌘K`/`Ctrl K` or `/`. Inline listbox (no modal) over pages, sections and settings; shows the setting key. Enter jumps, focuses the control and briefly rings it. |
| (?) | Beside every setting: what it does, when to change it, the default, and the config key. Toggles inline. |
| Phones (≤860 px) | Sidebar slides in from the Menu button; Escape or any navigation closes it. Strip becomes 2×2. |

URLs are `#page` or `#page/section-id`, so every page and section is linkable.

## Overview

Read-only by design: agents (sorted needs-you, working, idle, done; done drops off after 2 min) and
waiting questions with their choices and time left. Answers happen on the badge, not in the browser.
Polls `/v1/status`, `/v1/requests` and `/v1/health` every 5 s.

## Rules

- No inline scripts or styles (CSP `default-src 'self'`); all text via `textContent`.
- No gradient text, eyebrow labels, coloured side stripes, nested cards or modals for non-blocking tasks.
- Motion only for the Find ring and the phone menu, and off under `prefers-reduced-motion`.
- Every form keeps its CLI twin (`.cli`) so anything done here can be scripted.
