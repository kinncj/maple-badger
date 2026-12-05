# Start at login

Run the companion in the background whenever you log in, so the badge always has something to talk to. On macOS
that's a launchd agent; on Linux, a systemd user service. Both run as you, not as root.

<!-- toc -->

## In plain words

- **One switch or one command.** On the setup page, **Badge > Start at login**; in a terminal,
  `maple-badger service install`.
- **Run it from your usual terminal.** The service keeps that terminal's `PATH`, so it finds `herdr` and `gh` the
  same way.
- **Stop any `maple-badger serve` you started by hand first**; two companions can't share the port.
- **After an update, run `maple-badger service restart`** so it runs the new version.

## On the setup page

Open the setup page (`maple-badger ui`), go to **Badge**, and turn on **Start the companion when I log in**.

The switch only changes what happens at your next login. It never stops or starts the companion that's serving the
page, so:

- **Turning it on** while you run `maple-badger serve` from a terminal leaves that one running; the service takes
  over at your next login.
- **Turning it off** while the login service is what's running leaves it running until you log out or stop it; it
  just won't start again.

The note under the switch says which case you're in, and shows the service file.

## The command

```sh
maple-badger service install     # write the service, start it now and at every login
maple-badger service status      # is it installed and running? where is its log?
maple-badger service restart     # after updating maple-badger
maple-badger service uninstall   # stop it and remove it
```

`maple-badger service install --dry-run` prints the file it would write and changes nothing. Running `install`
again rewrites the file and restarts the service, which is how to pick up a new `PATH` or a moved binary.

The service runs `maple-badger serve --open=false` with your saved settings, and the service manager restarts it if
it crashes. Open the setup page with `maple-badger ui` whenever you want it.

| | macOS | Linux |
| --- | --- | --- |
| The file | `~/Library/LaunchAgents/io.github.kinncj.maple-badger.plist` | `~/.config/systemd/user/badger.service` |
| The log | `~/Library/Logs/badger/serve.log` | `journalctl --user -u badger` |

The service copies these variables from the terminal you install it from, when they are set: `PATH`,
`BADGER_HOME`, `XDG_CONFIG_HOME`, `HERDR_SOCKET` and `GH_HOST`.

> [!NOTE]
> On macOS, you may see "Background item added" for `maple-badger`: that's this agent, listed under
> **System Settings > General > Login Items & Extensions**. Bluetooth keeps working: the companion still starts its
> helper as *Badger.app*, which holds the Bluetooth permission.

On Linux, the udev rule from [Install](install.md#linux-usb-access) is still needed for USB: the service runs as
you, with your permissions.

> [!TIP]
> A Linux user service runs while you're logged in. To keep the companion running when you're not (a desk machine
> you reach over SSH, say), run `sudo loginctl enable-linger "$USER"` once.

`maple-badger uninstall` removes the service too, along with your hooks and data.

## By hand

The command writes the same files as the steps below, so use these only if you want to adjust the file yourself.

### macOS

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

### Linux

This writes a systemd user service to `~/.config/systemd/user/badger.service` and enables it:

```sh
BIN="$(command -v maple-badger)"
mkdir -p ~/.config/systemd/user
cat > ~/.config/systemd/user/badger.service <<UNIT
[Unit]
Description=maple-badger badge companion
Documentation=https://kinncj.github.io/maple-badger/docs/start-at-login.html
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
