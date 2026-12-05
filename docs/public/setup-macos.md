# Tutorial: set up on macOS

Everything from a fresh Mac to a badge that answers your agents and starts with you, in order. About ten minutes, no
`sudo`, and the badge plugged in with a data cable.

<!-- toc -->

## In plain words

1. Install: `curl -fsSL https://raw.githubusercontent.com/kinncj/maple-badger/main/infra/install.sh | sh`
2. Start the companion at login: `maple-badger service install`.
3. Put the app on the badge: `maple-badger badge install`.
4. Connect your agents: `maple-badger hooks install`.
5. Ask a test question, and optionally pair Bluetooth (allow *Badger.app* when macOS asks) or Wi-Fi.

## 1. Install

```sh
curl -fsSL https://raw.githubusercontent.com/kinncj/maple-badger/main/infra/install.sh | sh
```

This puts `maple-badger` and `maple-badger-ble` in `~/.local/bin`, without `sudo`, for Apple silicon or Intel. If
the script says `~/.local/bin` is not on your `PATH`, add the line it prints to `~/.zshrc` and open a new terminal.
Check:

```sh
maple-badger version
```

macOS needs no USB setup: the badge appears as `/dev/cu.usbmodem...` and you can open it straight away.

## 2. Start the companion at login

```sh
maple-badger service install
```

This writes a launchd agent (`~/Library/LaunchAgents/io.github.kinncj.maple-badger.plist`), loads it for every login
and starts it now. It runs as you, keeps your settings, and restarts if it crashes. macOS may show **Background
item added** for `maple-badger`: that's this agent, listed under **System Settings > General > Login Items &
Extensions**. Check:

```sh
maple-badger service status      # Starts at login: running (pid ...)
maple-badger health              # "connected": true once the badge is found
```

The companion found the badge and started the app on it: the badge shows **Now**. You can also turn this on or off
later on the setup page, under **Badge > Start at login**.

> [!NOTE]
> Prefer running it by hand? Skip this step and run `maple-badger serve` in a terminal instead (it also opens the
> setup page). Don't do both: they would fight over the same port. See [Start at login](start-at-login.md).

## 3. Put the app on the badge

```sh
maple-badger badge install
```

The badge switches to USB disk mode (it appears in Finder for a moment), the app is copied over, and it restarts
twice (up to a minute). Afterwards *Maple Badger* is in the badge's menu, so the badge can run it without the cable.

The same button is on the setup page: `maple-badger ui` opens it, then **Badge > Install on badge**.

## 4. Connect your agents

```sh
maple-badger hooks install
```

This adds hooks to every agent harness it finds (Claude Code, Copilot CLI, Codex and others), so their sessions,
questions and approvals reach the badge. Running your agents in [Herdr](https://github.com/herdrdev/herdr) as well
gives the best experience: every pane appears on the badge by itself. [Connect your agents](agents.md) has the
details, including approvals on the badge (`--gate`).

## 5. Ask a test question

```sh
maple-badger ask -q "Deploy to staging?" -c Yes -c No
```

The question takes over the badge. Press **Down** and **Select** to answer; the command prints your choice. Try the
other kinds too:

```sh
maple-badger ask -q "Which checks?" -c Lint -c Tests -c Build --multi   # tick several, then Send
maple-badger ask -q "Anything to add?" -c Yes -c No --text              # also type an answer on the setup page
```

## 6. Optional: Bluetooth or Wi-Fi

With the badge still plugged in:

```sh
maple-badger pair --ble            # Bluetooth
maple-badger pair --wifi           # Wi-Fi: the badge and this Mac on the same network
```

The first Bluetooth connection asks for Bluetooth permission for *Badger.app*: allow it. The companion builds that
small app around `maple-badger-ble`, because macOS only grants Bluetooth to apps. If you said no, turn it on under
**System Settings > Privacy & Security > Bluetooth**.

Then unplug the badge and open *Maple Badger* from its menu; the header shows **BT** or **Wi-Fi**. See
[Bluetooth and Wi-Fi](wireless.md).

## 7. Check it after logging in again

Log out and back in (or restart), then:

```sh
maple-badger service status
```

## Keeping it up to date

```sh
curl -fsSL https://raw.githubusercontent.com/kinncj/maple-badger/main/infra/install.sh | sh
maple-badger service restart
maple-badger badge install       # when the release notes mention the badge app
```

## When something's off

| You see | Do this |
| --- | --- |
| `a companion is already running on 127.0.0.1:7341` | Stop the `maple-badger serve` in your terminal, then `service install` again |
| `connected: false` with the badge plugged in | Use a data cable; check `ls /dev/cu.usbmodem*` |
| Bluetooth never connects | Allow *Badger.app* under **Privacy & Security > Bluetooth** |
| Logs | `tail -f ~/Library/Logs/badger/serve.log` |

More in [Troubleshooting](troubleshooting.md).
