# infra

Packaging and service definitions.

- `install.sh`: installs `maple-badger` and `maple-badger-ble` from a GitHub release into
  `~/.local/bin` (`--prefix`, `--version`; env `BADGER_PREFIX`, `BADGER_VERSION`, `BADGER_REPO`,
  `BADGER_DOWNLOAD_URL` for a mirror). Verifies `checksums.txt`. Uses `gh` when signed in, so it works
  for a private repo. No sudo, no login service: it prints the udev step instead.
- `launchd/`, `systemd/`: per-user login service templates, rendered by `core/service` and
  installed with `maple-badger service install`.
- `udev/70-badger-badge.rules`: serial access to `2E8A:1101` for the logged-in user. Shipped inside
  the Linux release archives.

Releases are built by `.github/workflows/release.yml` (`make dist-linux`, `make dist-darwin`,
`make package`).

Still open: a signed and notarized macOS build. Today the binaries are unsigned; the companion
ad-hoc signs the `Badger.app` it builds around `maple-badger-ble` for Bluetooth permission, and
files fetched with curl or gh carry no quarantine flag.
