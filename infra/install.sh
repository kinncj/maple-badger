#!/bin/sh
# Install maple-badger and maple-badger-ble from a GitHub release.
#
#   curl -fsSL https://raw.githubusercontent.com/kinncj/maple-badger/main/infra/install.sh | sh
#   sh install.sh [--version v0.1.0] [--prefix ~/.local]
#   Env: BADGER_VERSION, BADGER_PREFIX, BADGER_REPO, BADGER_DOWNLOAD_URL (mirror; needs a version)
#
# Uses `gh` when it is installed and signed in (works for private repos), else curl.
# Verifies the archive against the release's checksums.txt. Never uses sudo, and does
# not install a login service or udev rule: it prints those steps instead.
set -eu

REPO="${BADGER_REPO:-kinncj/maple-badger}"
VERSION="${BADGER_VERSION:-latest}"
PREFIX="${BADGER_PREFIX:-$HOME/.local}"
# A directory holding the release files instead of GitHub (a mirror, or a local test).
BASE_URL="${BADGER_DOWNLOAD_URL:-}"

say() { printf '%s\n' "$*"; }
die() { printf 'maple-badger install: %s\n' "$*" >&2; exit 1; }

while [ $# -gt 0 ]; do
	case "$1" in
	--version) [ $# -ge 2 ] || die "--version needs a tag"; VERSION="$2"; shift 2 ;;
	--prefix) [ $# -ge 2 ] || die "--prefix needs a directory"; PREFIX="$2"; shift 2 ;;
	-h | --help) sed -n '2,10p' "$0" 2>/dev/null | sed 's/^# \{0,1\}//'; exit 0 ;;
	*) die "unknown option $1" ;;
	esac
done

case "$(uname -s)" in
Darwin) os=darwin ;;
Linux) os=linux ;;
*) die "unsupported OS $(uname -s) (macOS and Linux only)" ;;
esac
case "$(uname -m)" in
x86_64 | amd64) arch=amd64 ;;
arm64 | aarch64) arch=arm64 ;;
*) die "unsupported CPU $(uname -m) (amd64 and arm64 only)" ;;
esac

use_gh=0
if [ -n "$BASE_URL" ]; then
	command -v curl >/dev/null 2>&1 || die "needs curl"
	[ "$VERSION" != latest ] || die "BADGER_DOWNLOAD_URL needs --version"
elif command -v gh >/dev/null 2>&1 && gh auth status >/dev/null 2>&1; then
	use_gh=1
elif ! command -v curl >/dev/null 2>&1; then
	die "needs curl, or gh signed in"
fi

if [ "$VERSION" = latest ]; then
	if [ "$use_gh" = 1 ]; then
		VERSION=$(gh release view --repo "$REPO" --json tagName --jq .tagName) || die "no release found in $REPO"
	else
		url=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/$REPO/releases/latest") ||
			die "no release found in $REPO (private repo? sign in with \`gh auth login\` and run again)"
		VERSION=${url##*/}
	fi
fi
[ -n "$VERSION" ] && [ "$VERSION" != latest ] || die "could not resolve the latest release of $REPO"

archive="maple-badger_${VERSION#v}_${os}_${arch}.tar.gz"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT INT TERM

say "Downloading $archive ($REPO $VERSION)"
if [ "$use_gh" = 1 ]; then
	gh release download "$VERSION" --repo "$REPO" --dir "$tmp" --pattern "$archive" --pattern checksums.txt ||
		die "download failed"
else
	base="${BASE_URL:-https://github.com/$REPO/releases/download/$VERSION}"
	curl -fsSL -o "$tmp/$archive" "$base/$archive" || die "download failed: $base/$archive"
	curl -fsSL -o "$tmp/checksums.txt" "$base/checksums.txt" || die "download failed: $base/checksums.txt"
fi

want=$(awk -v f="$archive" '$2 == f || $2 == "*" f { print $1 }' "$tmp/checksums.txt")
[ -n "$want" ] || die "$archive is not listed in checksums.txt"
if command -v sha256sum >/dev/null 2>&1; then
	got=$(sha256sum "$tmp/$archive" | awk '{print $1}')
else
	got=$(shasum -a 256 "$tmp/$archive" | awk '{print $1}')
fi
[ "$want" = "$got" ] || die "checksum mismatch for $archive"

tar -xzf "$tmp/$archive" -C "$tmp"
mkdir -p "$PREFIX/bin"
for b in maple-badger maple-badger-ble; do
	[ -f "$tmp/$b" ] || die "$b missing from $archive"
	# Write next to the target then rename, so a running `maple-badger serve` keeps its file.
	cp "$tmp/$b" "$PREFIX/bin/.$b.new"
	chmod 0755 "$PREFIX/bin/.$b.new"
	mv -f "$PREFIX/bin/.$b.new" "$PREFIX/bin/$b"
done
if [ "$os" = linux ] && [ -f "$tmp/70-badger-badge.rules" ]; then
	mkdir -p "$PREFIX/share/maple-badger"
	cp "$tmp/70-badger-badge.rules" "$PREFIX/share/maple-badger/"
fi
if [ "$os" = darwin ]; then
	xattr -d com.apple.quarantine "$PREFIX/bin/maple-badger" "$PREFIX/bin/maple-badger-ble" 2>/dev/null || true
fi

say "Installed maple-badger $("$PREFIX/bin/maple-badger" version) to $PREFIX/bin"
case ":$PATH:" in
*":$PREFIX/bin:"*) ;;
*) say "" && say "$PREFIX/bin is not on your PATH. Add it, for example:" && say "  export PATH=\"$PREFIX/bin:\$PATH\"" ;;
esac

if [ -e "$PREFIX/bin/badger" ] || [ -e "$PREFIX/bin/badger-ble" ]; then
	say ""
	say "An older install named badger is still in $PREFIX/bin. Run \`maple-badger hooks install\`"
	say "so your hooks point at the new binary, then remove the old one:"
	say "  rm -f \"$PREFIX/bin/badger\" \"$PREFIX/bin/badger-ble\""
fi

if [ "$os" = linux ] && [ ! -e /etc/udev/rules.d/70-badger-badge.rules ]; then
	say ""
	say "To open the badge's serial port without joining the dialout group, add the udev rule (needs sudo):"
	say "  sudo cp \"$PREFIX/share/maple-badger/70-badger-badge.rules\" /etc/udev/rules.d/"
	say "  sudo udevadm control --reload && sudo udevadm trigger"
fi

say ""
say "Next:"
say "  maple-badger serve           # start the companion and open the setup page"
say "  maple-badger service install # or: start it now and at every login"
say "  maple-badger hooks install   # connect your coding agents"
say "If maple-badger serve is already running, restart it to use the new version (maple-badger service restart for the login service)."
