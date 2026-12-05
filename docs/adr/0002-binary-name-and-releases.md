# ADR 0002: Ship as `maple-badger`, released from GitHub Actions

## Context

The CLI was installed as `badger`. That name is taken on many machines and package managers
(for example the Dgraph Badger database CLI), so a `badger` on PATH may not be ours. There was also no CI, no
release pipeline and no way to install without building from source.

## Decision

- The binaries are `maple-badger` and `maple-badger-ble`, matching the product name, MAPLE Badger.
- The project lives at `github.com/kinncj/maple-badger`, which is also the Go module path, so
  `go install github.com/kinncj/maple-badger/app/companion/cmd/maple-badger@latest` works. The
  launchd label becomes `io.github.kinncj.maple-badger` (the login service was never exposed, so
  nothing installed uses the old one).
- State does not move: `~/.config/badger` (and `$BADGER_HOME`), the `BADGER_*` variables,
  `Badger.app` and its bundle ID stay. Renaming them would orphan existing pairings, tokens,
  settings and the macOS Bluetooth permission for no user-visible gain.
- Hook configs are written with the binary's absolute path and recognised by `hook --from <harness>`,
  so `maple-badger hooks install` replaces entries an older `badger` wrote.
- GitHub Actions runs `make ci` on Linux and macOS for every push and pull request. A semver tag (`v1.2.3`, or `v1.2.3-rc.1` for a pre-release) builds
  Linux on Ubuntu and macOS on a Mac runner (cgo for CoreBluetooth), packages
  `maple-badger_<version>_<os>_<arch>.tar.gz` with `checksums.txt`, attests provenance, and publishes
  a release. `infra/install.sh` installs from it without sudo.

## Consequences

- Existing users must run `maple-badger hooks install` once and delete the old `badger` binaries;
  the install script says so when it finds them.
- The macOS Bluetooth helper's bundle executable is renamed, so `Badger.app` is rebuilt and
  re-signed on first run. Expect one new Bluetooth permission prompt.
- macOS binaries are still unsigned. A Developer ID signing and notarization step is future work.
