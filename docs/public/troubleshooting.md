# Troubleshooting

Start with `maple-badger health`: it says whether the companion is up and how the badge is connected. Then find
your problem below.

<!-- toc -->

## The badge says "offline"

The badge hasn't heard from the companion for 8 seconds.

- Is `maple-badger serve` running? `maple-badger health` fails if not.
- **On USB:** another program may hold the port (a serial monitor, Thonny, the badge editor). Close it.
- **Over Wi-Fi:** the badge and computer must be on the same network, and port 7342 must be reachable. If your
  computer's address changed, pair again.
- **Over Bluetooth:** is Bluetooth on? On macOS, check that *Badger.app* is allowed under **Privacy & Security >
  Bluetooth**. `~/.config/badger/ble-bridge.log` has the helper's side.

## "not paired"

The badge has never been paired for wireless use, or its pairing was cleared. Plug it in and run
`maple-badger pair --ble` or `--wifi`. See [Bluetooth and Wi-Fi](wireless.md).

## "no badge on USB" in the log

The companion is watching for a badge on USB. That's expected while the badge is on Bluetooth or Wi-Fi, or
unplugged; it is logged once. When you plug a badge in, it is picked up within two seconds.

## `a companion is already running` or `no login service installed`

Something is already on port 7341. `maple-badger service status` says what: often it's the login service, turned off
on the setup page but still running until you log out. `maple-badger stop` stops whatever is running; then
`maple-badger service install` (or `serve`) starts fresh.

## Bluetooth connects, then drops after a few seconds (Linux)

Versions before 1.0.2 wrote Bluetooth messages in pieces too big for the badge on Linux, so the first long message
broke the link. Update, run `maple-badger service restart`, and **Install on badge** again.

## Wi-Fi stopped working after it had worked

Check **Wireless** on the setup page, or `wifi_enabled` in `~/.config/badger/config.json`. Before 1.0.2, saving
any setting on a setup page opened before you paired could switch Wi-Fi back off. Turn it on again, or pair again.

## "Badge port blocked", or `no_access`

The badge is plugged in, but Linux won't let you open its serial port. The setup page shows **Badge port blocked**,
and `maple-badger pair` or `badge install` fail with `no_access`. Add the udev rule, then unplug and plug the badge
in:

```sh
sudo cp ~/.local/share/maple-badger/70-badger-badge.rules /etc/udev/rules.d/   # left there by the installer
# or: maple-badger service udev | sudo tee /etc/udev/rules.d/70-badger-badge.rules
sudo udevadm control --reload && sudo udevadm trigger
```

## The companion can't find the badge on USB

- **Linux:** add the udev rule (see [Install](install.md#linux-usb-access)), then unplug and plug in again.
- Use a data cable: some USB-C cables only charge.
- If auto-detect still misses it, set the port on the setup page's **Badge** page, or `serve --port /dev/ttyACM0`.

## Install on badge fails or hangs

The badge has to switch to USB disk mode and show up as a drive.

- **Linux:** the drive must be mounted, which most desktops do on their own. Otherwise mount it and try again.
- Wait for the badge to restart fully (up to a minute) before trying again.
- If the badge is stuck, press **RESET** on its back, and **Install on badge** again.

## Maple Badger isn't in the badge menu

Use **Install on badge** once. Without it, the companion runs the app only while the badge is on USB.

## Questions don't reach the badge

- `maple-badger list` shows waiting questions. If yours is there, check the badge's connection.
- A new question from the same session replaces the old one.
- Questions that want a number, a date or more than five options stay in the terminal. Free-text questions come to
  the badge with **Yes**, **No** and **Use your judgement**; type anything else on the setup page.
- With `--lights questions` or `off`, the case lights won't flag other states.

## An agent doesn't appear

- Run `maple-badger hooks install --dry-run` to see whether its harness was found and its hooks are current.
- Codex asks you to approve new hooks: run `/hooks` in Codex.
- Agents disappear 30 minutes after their last event, and muted ones are under **N hidden**.

## Pull requests don't appear

GitHub is off by default; turn it on under **Agents**. It needs the GitHub CLI signed in: `gh auth status`.

## "Not sent: question expired" (or changed)

The question finished or changed while you were choosing, so the answer was refused on purpose. The badge shows the
current question.

## Port 7341 is in use

Another `maple-badger serve` is probably running, perhaps the one [started at login](start-at-login.md) (`maple-badger service status`). Stop it, or use `serve --addr 127.0.0.1:7351` (the CLI and hooks
find the new address in the `endpoint` file).
