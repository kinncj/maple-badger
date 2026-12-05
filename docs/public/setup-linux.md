# Tutorial: set up on Linux

Everything from a fresh machine to a badge that answers your agents and starts with you, in order. About ten
minutes, one `sudo` (for the USB rule), and the badge plugged in with a data cable.

<!-- toc -->

## In plain words

1. Install: `curl -fsSL https://raw.githubusercontent.com/kinncj/maple-badger/main/infra/install.sh | sh`
2. Let yourself open the badge's USB port: copy the udev rule, reload, replug.
3. Start the companion at login: `maple-badger service install`.
4. Put the app on the badge: `maple-badger badge install`.
5. Connect your agents: `maple-badger hooks install`.
6. Ask a test question, and optionally pair Bluetooth or Wi-Fi.

## 1. Install

```sh
curl -fsSL https://raw.githubusercontent.com/kinncj/maple-badger/main/infra/install.sh | sh
```

This puts `maple-badger` and `maple-badger-ble` in `~/.local/bin`, without `sudo`, and leaves the badge's udev rule
in `~/.local/share/maple-badger/`. If the script says `~/.local/bin` is not on your `PATH`, add the line it prints to
your shell's startup file and open a new terminal. Check:

```sh
maple-badger version
```

## 2. Let yourself open the badge's USB port

The badge shows up as `/dev/ttyACM0` (or `ttyACM1`, ...), which normally only `root` and the `uucp` or `dialout`
group may open. The udev rule gives the person logged in at the computer access to the badge, and nothing else:

```sh
sudo cp ~/.local/share/maple-badger/70-badger-badge.rules /etc/udev/rules.d/
sudo udevadm control --reload && sudo udevadm trigger
```

Then **unplug the badge and plug it in again**. Check that you have access:

```sh
getfacl -p /dev/ttyACM* | grep "user:$USER"     # should print user:<you>:rw-
```

> [!TIP]
> Skip this step and the companion still runs, but the setup page shows **Badge port blocked** and the log says
> "badge on USB, but this user may not open it". That always means this rule.

## 3. Start the companion at login

```sh
maple-badger service install
```

This writes a systemd user service (`~/.config/systemd/user/badger.service`), enables it for every login and
starts it now. It runs as you, keeps your settings, and restarts if it crashes. Check:

```sh
maple-badger service status      # Starts at login: running (pid ...)
maple-badger health              # "connected": true once the badge is found
```

The companion found the badge and started the app on it: the badge shows **Now**. You can also turn this on or off
later on the setup page, under **Badge > Start at login**.

> [!NOTE]
> Prefer running it by hand? Skip this step and run `maple-badger serve` in a terminal instead. Don't do both: they
> would fight over the same port. See [Start at login](start-at-login.md) for more.

## 4. Put the app on the badge

```sh
maple-badger badge install
```

The badge switches to USB disk mode, the app is copied over, and it restarts twice (up to a minute). Your desktop
needs to mount the badge's disk when it appears, which GNOME, KDE and most others do by themselves. Afterwards
*Maple Badger* is in the badge's menu, so the badge can run it without the cable.

The same button is on the setup page: `maple-badger ui` opens it, then **Badge > Install on badge**.

## 5. Connect your agents

```sh
maple-badger hooks install
```

This adds hooks to every agent harness it finds (Claude Code, Copilot CLI, Codex and others), so their sessions,
questions and approvals reach the badge. Running your agents in [Herdr](https://github.com/herdrdev/herdr) as well
gives the best experience: every pane appears on the badge by itself. [Connect your agents](agents.md) has the
details, including approvals on the badge (`--gate`).

## 6. Ask a test question

```sh
maple-badger ask -q "Deploy to staging?" -c Yes -c No
```

The question takes over the badge. Press **Down** and **Select** to answer; the command prints your choice. Try the
other kinds too:

```sh
maple-badger ask -q "Which checks?" -c Lint -c Tests -c Build --multi   # tick several, then Send
maple-badger ask -q "Anything to add?" -c Yes -c No --text              # also type an answer on the setup page
```

## 7. Optional: Bluetooth or Wi-Fi

With the badge still plugged in:

```sh
maple-badger pair --ble            # Bluetooth: needs Bluetooth on (bluetoothctl power on)
maple-badger pair --wifi           # Wi-Fi: the badge and this computer on the same network
```

Then unplug the badge and open *Maple Badger* from its menu; the header shows **BT** or **Wi-Fi**. See
[Bluetooth and Wi-Fi](wireless.md).

## 8. Check it after logging in again

Log out and back in (or reboot), then:

```sh
maple-badger service status
```

The service only runs while you're logged in, which is when your agents run too.

## Keeping it up to date

```sh
curl -fsSL https://raw.githubusercontent.com/kinncj/maple-badger/main/infra/install.sh | sh
maple-badger service restart
maple-badger badge install       # when the release notes mention the badge app
```

## When something's off

| You see | Do this |
| --- | --- |
| **Badge port blocked**, or `no_access` | Step 2: add the udev rule, then replug |
| `a companion is already running on 127.0.0.1:7341` | Stop the `maple-badger serve` in your terminal, then `service install` again |
| `connected: false` with the badge plugged in | Use a data cable; check `ls /dev/ttyACM*` |
| Logs | `journalctl --user -u badger.service -f` |

More in [Troubleshooting](troubleshooting.md).
