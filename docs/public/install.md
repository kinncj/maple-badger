# Install

MAPLE Badger is one program, `maple-badger`, plus a small Bluetooth helper, `maple-badger-ble`, that it starts when
you use Bluetooth. Both run on macOS and Linux, on Apple silicon, Intel and ARM.

<!-- toc -->

> [!TIP]
> Want the whole thing in order, USB access and start-at-login included? Follow the tutorial for
> [Linux](setup-linux.md) or [macOS](setup-macos.md).

## In plain words

- **One line:** `curl -fsSL https://raw.githubusercontent.com/kinncj/maple-badger/main/infra/install.sh | sh`
- **It goes in your home folder:** `~/.local/bin`, no `sudo`, and nothing starts at login.
- **On Linux,** add the udev rule it prints so you can reach the badge over USB.

## The install script

```sh
curl -fsSL https://raw.githubusercontent.com/kinncj/maple-badger/main/infra/install.sh | sh
```

The script:

1. picks the archive for your system from the latest release on GitHub;
2. checks it against the release's `checksums.txt` and stops if the SHA-256 differs;
3. puts `maple-badger` and `maple-badger-ble` in `~/.local/bin`;
4. on Linux, also copies the badge's udev rule to `~/.local/share/maple-badger/`.

It never uses `sudo` and does not install a login service; `maple-badger service install` does that
([Start at login](start-at-login.md)). If `~/.local/bin` is not on your `PATH`, it tells you
the line to add.

| Option | Environment variable | Default |
| --- | --- | --- |
| `--version v0.1.0` | `BADGER_VERSION` | the latest release |
| `--prefix DIR` | `BADGER_PREFIX` | `~/.local` |
| | `BADGER_REPO` | `kinncj/maple-badger` |
| | `BADGER_DOWNLOAD_URL` | GitHub releases; set it to use a mirror (needs `--version`) |

When the [GitHub CLI](https://cli.github.com/) is installed and signed in, the script downloads with `gh`; otherwise
it uses `curl`.

> [!NOTE]
> Every release is built by GitHub Actions from a tagged commit, and its archives carry a
> [build provenance attestation](https://docs.github.com/en/actions/security-for-github-actions/using-artifact-attestations).
> Check one with `gh attestation verify maple-badger_*.tar.gz --repo kinncj/maple-badger`.

## Linux: USB access

The badge appears as a USB serial port (`/dev/ttyACM*`). To open it without joining the `dialout` group, add the
udev rule the script installed:

```sh
sudo cp ~/.local/share/maple-badger/70-badger-badge.rules /etc/udev/rules.d/
sudo udevadm control --reload && sudo udevadm trigger
```

Unplug the badge and plug it in again after adding the rule.

## From source

You need Go (the version in `go.mod`) and `make`:

```sh
git clone https://github.com/kinncj/maple-badger
cd maple-badger
make install          # builds and copies both programs to ~/.local/bin
```

`make build` puts them in `bin/` instead. `make help` lists every target.

## Update

Run the install script again. If `maple-badger serve` is running, restart it (for the [login service](start-at-login.md),
`maple-badger service restart`) to use the new version, and use
**Install on badge** on the setup page if the release notes mention the badge app.

## Coming from an older version called `badger`

Earlier builds installed a program called `badger`. Your settings and pairings carry over, because they live in
`~/.config/badger` either way. After installing:

```sh
maple-badger hooks install          # points your agents' hooks at the new program
rm -f ~/.local/bin/badger ~/.local/bin/badger-ble
```

Then use **Install on badge** once: the app now lives in the badge menu as *Maple Badger*, and the old *Agent Desk*
entry is removed.

## Uninstall

Stop `maple-badger serve`, then:

```sh
maple-badger uninstall --dry-run    # see what would be removed
maple-badger uninstall              # remove the login service, the hooks and ~/.config/badger; asks first
rm -f ~/.local/bin/maple-badger ~/.local/bin/maple-badger-ble
```

`--keep-hooks` and `--keep-data` narrow what is removed. Skills you copied into projects stay. To take the app off
the badge, delete `/system/apps/maple_badger` from the badge's USB disk.
