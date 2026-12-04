# ADR 0003: A website with a live demo on the badge simulator

## Context

The project had no public page and no user docs outside the README and the setup page. The badge is hard
to show in words, and most people who find the project don't have one yet. badger.github.io publishes a
web simulator for the Universe 2026 badge: MicroPython compiled to WebAssembly with the badge firmware API
and fonts (MIT, Pimoroni Ltd and GitHub, Inc.). It has no Bluetooth, Wi-Fi sockets, `cryptolib` or desk
sensors, and no way to load an app from a link.

## Decision

- A static site on GitHub Pages, built by `app/site/tools/build.py` (standard library Python; adapted from
  Maple Harness's builder so the two sites look and behave alike): the landing page `app/site/index.html`,
  the user docs from `docs/public/*.md` (listed in `docs/public/_nav.json`), and the live demo `app/site/try/`.
  `make site` builds into `_site/`; `.github/workflows/pages.yml` publishes it from `main`.
- The demo runs the badge app unchanged, the same `__init__.py` the companion installs, on a copy of the
  simulator we host ourselves. `app/site/try/simulator.lock.json` pins a badger.github.io commit and the
  SHA-256 of each file; `app/site/tools/simulator.py fetch` downloads and verifies them at build time, so the
  4 MB runtime is not committed and a changed upstream file fails the build. Repin with `simulator.py lock`.
- In place of a link, the demo defines `BADGER_LINK` as a class: `demo_companion.py`, a pretend companion
  that plays a scripted story and speaks the badge wire protocol (`sync`, `res`, `ans`, `act`). The badge
  app accepts a callable `BADGER_LINK` and uses the object it returns as its link. On a badge the name is
  never defined, so nothing changes there.
- The demo page draws the 2026 badge's form (printed panel over a clear case, UP/DOWN beside the screen,
  A/B/C below, case lights at the left) in our own colours and art, not GitHub's.
- The docs' badge screenshots are taken from the demo (`make site-shots`), so they show the badge's real
  fonts.

## Consequences

- Every user-facing change now touches `docs/public` as well as the setup page; the build fails on a broken
  link, anchor or image, and CI runs `make site-check`.
- Hosting the simulator means shipping its licence notices (`try/simulator/LICENSE`,
  `THIRD_PARTY.md`), which the demo page links.
- The demo is only as faithful as the simulator: no wireless, no sensors. Desk sensing and the link states
  can't be tried there, and the page says so.
- `make site-shots` needs Node, `playwright-core` and Chromium; nothing else in the build does.
