# Your first badge

From installed to your first answered question: start the companion, put the app on the badge, and ask it something.

<!-- toc -->

## In plain words

- **Start it:** `maple-badger serve`. It finds the badge on USB by itself.
- **Put the app on the badge:** open the setup page (`maple-badger ui`), go to **Badge** and press
  **Install on badge**. The badge restarts twice.
- **Ask it something:** `maple-badger ask -q "Ship it?" -c Yes -c No`, then press a button on the badge.

## 1. Start the companion

Plug the badge into your computer with a USB-C cable and run:

```sh
maple-badger serve
```

The companion listens on `http://127.0.0.1:7341`, finds the badge on USB, and starts the badge app on it straight
away, so you can try everything before installing anything on the badge. On macOS it also opens the setup page.

Leave it running. It prints what it does: the badge connecting, questions arriving, answers accepted.

## 2. Open the setup page

```sh
maple-badger ui
```

This opens the [setup page](setup-page.md) and signs you in with a link that works once. Its **Overview** shows what
the badge is showing right now.

## 3. Put the app on the badge

On the setup page, go to **Badge** and press **Install on badge**, or run:

```sh
maple-badger badge install
```

The badge switches to USB disk mode, the app is copied to `/system/apps/maple_badger`, and the badge restarts twice
(up to a minute). Afterwards *Maple Badger* is in the badge's menu, so the badge can run it on its own, over
[Bluetooth or Wi-Fi](wireless.md).

## 4. Ask a test question

```sh
maple-badger ask -q "Deploy to staging?" -c Yes -c No --ttl 2m
```

The question takes over the badge screen and the case lights pulse. Press **Down** to move to *No* if you like, then
**Select**. The command prints the choice you made and exits with `0`:

| Exit code | Meaning |
| --- | --- |
| `0` | Answered; the choice is on stdout |
| `2` | Expired: nobody answered in time |
| `3` | Cancelled, or replaced by a newer question from the same session |
| `1` | Error, for example the companion is not running |

Post a status the same way:

```sh
maple-badger status --state working --text "Running tests"
```

The **Try** page of the setup page does both with a click.

## 5. Connect your agents

```sh
maple-badger hooks install
```

That adds hooks to every agent harness it finds, so their sessions appear on the badge without the agents doing
anything. For the best experience, run your agents in [Herdr](https://github.com/herdrdev/herdr) too: each
pane shows up on the badge on its own. See [Connect your agents](agents.md) for the details, approvals on the badge (`--gate`), and agents that
call `maple-badger` themselves.

## Next

- [Using the badge](badge.md): what each screen means and what the buttons do.
- [Bluetooth and Wi-Fi](wireless.md): unplug the badge.
- [Start at login](start-at-login.md): keep the companion running in the background.
