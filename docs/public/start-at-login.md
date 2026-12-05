# Start at login

Run the companion in the background whenever you log in, so the badge always has something to talk to. On macOS
that's a launchd agent; on Linux, a systemd user service. Both run as you, not as root.

<!-- toc -->

## In plain words

- **Copy, paste, done.** Each section below writes one small file and loads it. Run it from the terminal where
  `maple-badger` and your tools (`herdr`, `gh`) are on your `PATH`.
- **It runs `maple-badger serve`** with your saved settings and without opening a browser. Open the setup page with
  `maple-badger ui` whenever you want it.
- **Stop any `maple-badger serve` you started by hand first**; two companions can't share the port.
- **After an update, restart the service** so it runs the new version.

## macOS

This writes a launchd agent to `~/Library/LaunchAgents/io.github.kinncj.maple-badger.plist` and loads it:

```sh
BIN="$(command -v maple-badger)"
mkdir -p ~/Library/LaunchAgents ~/Library/Logs/badger
cat > ~/Library/LaunchAgents/io.github.kinncj.maple-badger.plist <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>io.github.kinncj.maple-badger</string>
  <key>ProgramArguments</key>
  <array><string>$BIN</string><string>serve</string><string>--open=false</string></array>
  <key>EnvironmentVariables</key>
  <dict><key>PATH</key><string>$PATH</string></dict>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>
  <key>ThrottleInterval</key><integer>10</integer>
  <key>ProcessType</key><string>Interactive</string>
  <key>StandardOutPath</key><string>$HOME/Library/Logs/badger/serve.log</string>
  <key>StandardErrorPath</key><string>$HOME/Library/Logs/badger/serve.log</string>
</dict>
</plist>
PLIST
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/io.github.kinncj.maple-badger.plist
```

It starts now and at every login, and launchd restarts it if it crashes.

| To | Run |
| --- | --- |
| Check it | `launchctl print gui/$(id -u)/io.github.kinncj.maple-badger \| head -20`, or `maple-badger health` |
| Read the log | `tail -f ~/Library/Logs/badger/serve.log` |
| Restart it (after an update) | `launchctl kickstart -k gui/$(id -u)/io.github.kinncj.maple-badger` |
| Stop it until next login | `launchctl bootout gui/$(id -u)/io.github.kinncj.maple-badger` |
| Remove it | the line above, then `rm ~/Library/LaunchAgents/io.github.kinncj.maple-badger.plist` |

> [!NOTE]
> macOS may show "Background item added" for `maple-badger`; that's this agent, and it is listed under
> **System Settings > General > Login Items & Extensions**. Bluetooth keeps working: the companion still starts its
> helper as *Badger.app*, which holds the Bluetooth permission.

## Linux

This writes a systemd user service to `~/.config/systemd/user/badger.service` and enables it:

```sh
BIN="$(command -v maple-badger)"
mkdir -p ~/.config/systemd/user
cat > ~/.config/systemd/user/badger.service <<UNIT
[Unit]
Description=maple-badger badge companion
Documentation=https://kinncj.github.io/maple-badger/
After=network.target

[Service]
Type=simple
ExecStart=$BIN serve --open=false
Environment="PATH=$PATH"
Restart=on-failure
RestartSec=5

[Install]
WantedBy=default.target
UNIT
systemctl --user daemon-reload
systemctl --user enable --now badger.service
```

It starts now and at every login, and systemd restarts it if it fails.

| To | Run |
| --- | --- |
| Check it | `systemctl --user status badger`, or `maple-badger health` |
| Read the log | `journalctl --user -u badger -f` |
| Restart it (after an update) | `systemctl --user restart badger` |
| Stop it until next login | `systemctl --user stop badger` |
| Remove it | `systemctl --user disable --now badger`, then `rm ~/.config/systemd/user/badger.service` |

For USB, the udev rule from [Install](install.md#linux-usb-access) is still needed: the service runs as you, with
your permissions.

> [!TIP]
> A user service runs while you're logged in. To keep the companion running when you're not (on a desk machine
> you reach over SSH, say), run `sudo loginctl enable-linger "$USER"` once.

## Good to know

- **Settings** come from the setup page, as always; the service passes no flags besides `--open=false`. Change
  something on the setup page and it applies right away.
- **`PATH` is fixed when you write the file.** If you later install `herdr` or `gh` somewhere new, run the commands
  again to rewrite it.
- **A different state folder** (`BADGER_HOME`): add it next to `PATH`, as another key in the plist's
  `EnvironmentVariables` or another `Environment=` line in the unit.
- **Uninstalling** with `maple-badger uninstall` doesn't remove the service. Remove it first, as above.
- A `maple-badger service install` command that writes these same files is planned.
