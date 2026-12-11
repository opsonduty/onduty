#!/bin/sh
# Install onduty: downloads the release binary for this machine, verifies its
# SHA-256 against the release's checksums.txt and installs it.
#
#   curl -fsSL https://raw.githubusercontent.com/opsonduty/onduty/main/install.sh | sudo sh
#       as root: installs to /usr/local/bin, so `sudo onduty diagnose` works
#   curl -fsSL https://raw.githubusercontent.com/opsonduty/onduty/main/install.sh | sh
#       as a normal user: installs to ~/.local/bin, no root needed
#
# Environment:
#   ONDUTY_VERSION       release tag to install, e.g. v0.1.0 (default: latest)
#   ONDUTY_INSTALL_DIR   where to put the binary (default: /usr/local/bin as
#                        root, ~/.local/bin otherwise)
#   ONDUTY_BASE_URL      download base, for mirrors/testing
#                        (default: https://github.com/opsonduty/onduty/releases)
set -eu

REPO_URL="https://github.com/opsonduty/onduty/releases"

say() { printf 'onduty-install: %s\n' "$*" >&2; }
die() { say "error: $*"; exit 1; }

fetch() { # url dest
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL --proto '=https,file' --retry 2 -o "$2" "$1"
	elif command -v wget >/dev/null 2>&1; then
		wget -q -O "$2" "$1"
	else
		die "need curl or wget"
	fi
}

sha256() { # file -> hex digest
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | cut -d' ' -f1
	elif command -v shasum >/dev/null 2>&1; then
		shasum -a 256 "$1" | cut -d' ' -f1
	elif command -v openssl >/dev/null 2>&1; then
		openssl dgst -sha256 -r "$1" | cut -d' ' -f1
	else
		die "need sha256sum, shasum or openssl to verify the download"
	fi
}

main() {
	[ "$(uname -s)" = Linux ] || die "onduty runs on Linux only (this is $(uname -s))"
	case "$(uname -m)" in
		x86_64 | amd64) arch=amd64 ;;
		aarch64 | arm64) arch=arm64 ;;
		*) die "no release binary for $(uname -m) (amd64 and arm64 only); build from source: make build" ;;
	esac

	version="${ONDUTY_VERSION:-latest}"
	base="${ONDUTY_BASE_URL:-$REPO_URL}"
	if [ "$version" = latest ]; then
		url="$base/latest/download"
	else
		url="$base/download/$version"
	fi
	asset="onduty_linux_$arch"
	if [ "$(id -u)" = 0 ]; then
		dir="${ONDUTY_INSTALL_DIR:-/usr/local/bin}"
	else
		dir="${ONDUTY_INSTALL_DIR:-$HOME/.local/bin}"
	fi

	tmp="$(mktemp -d)"
	trap 'rm -rf "$tmp"' EXIT INT TERM

	say "downloading $asset ($version)"
	fetch "$url/$asset" "$tmp/$asset" || die "download failed: $url/$asset"
	fetch "$url/checksums.txt" "$tmp/checksums.txt" || die "download failed: $url/checksums.txt"

	want="$(awk -v f="$asset" '$2 == f || $2 == "*" f { print $1 }' "$tmp/checksums.txt")"
	[ -n "$want" ] || die "$asset is not listed in checksums.txt"
	got="$(sha256 "$tmp/$asset")"
	[ "$got" = "$want" ] || die "checksum mismatch for $asset: got $got, want $want"
	say "checksum OK ($got)"

	mkdir -p "$dir"
	chmod 0755 "$tmp/$asset"
	mv -f "$tmp/$asset" "$dir/onduty"
	say "installed $("$dir/onduty" version 2>/dev/null || echo onduty) to $dir/onduty"

	# sudo searches only its secure_path (/usr/local/bin is in it on every
	# major distro; ~/.local/bin never is): print the command that works.
	case "$dir" in
		/usr/local/bin | /usr/bin) cmd="sudo onduty diagnose" ;;
		"$HOME/.local/bin") cmd="sudo ~/.local/bin/onduty diagnose" ;;
		*) cmd="sudo $dir/onduty diagnose" ;;
	esac
	say "run: $cmd"
}

# Everything runs from main, so a truncated download executes nothing.
main "$@"
