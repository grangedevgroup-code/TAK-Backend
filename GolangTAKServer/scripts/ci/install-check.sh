#!/bin/sh
# install-check.sh PROGRAM  installs the published release with the documented script, updates it to PROGRAM, uses it and removes it.
set -eu
program="$1"
scripts="$(cd "$(dirname "$0")/.." && pwd)"
installed=/usr/local/bin/golangtakserver
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

as_root() { if [ "$(id -u)" -eq 0 ]; then "$@"; else sudo "$@"; fi; }
fail() { echo "FAIL: $1"; tail -30 "$work/log" 2>/dev/null || true; exit 1; }
can_download() { for tool in curl wget fetch ftp; do if command -v "$tool" >/dev/null 2>&1; then return 0; fi; done; return 1; }
quiet() { "$@" > "$work/log" 2>&1; }

if ! can_download; then
	quiet apt-get -qq update && quiet apt-get -qq install -y curl ca-certificates || fail "a system without a download program"
fi

# With GitHub's lookup address out of reach, the script has to find the release without it.
as_root sh -c 'echo "127.0.0.1 api.github.com" >> /etc/hosts'

if [ "${RELEASE:-yes}" = yes ]; then
	quiet sh "$scripts/install.sh" || fail "installing the published release"
	echo "release: $("$installed" version)"
	quiet as_root "$installed" selftest || fail "the published release does not pass its own test"
fi

quiet env GOLANGTAKSERVER_BINARY="$program" sh "$scripts/install.sh" || fail "installing this build"
echo "this build: $("$installed" version)"
"$installed" version | grep -q "GolangTAKServer ${VERSION:-ci} " || fail "the old program is still there"
quiet as_root "$installed" selftest || fail "this build does not pass its own test"
quiet as_root "$installed" user add alice --groups Blue || fail "adding a user"
as_root "$installed" user list | grep -q alice || fail "the new user is not in the list"
quiet as_root "$installed" user package alice --out-file "$work/alice.zip" || fail "writing a connection package"
as_root test -s "$work/alice.zip" || fail "the connection package is empty"
quiet as_root "$installed" uninstall --purge || fail "removing the server"
[ ! -e "$installed" ] || fail "the program is still there after it was removed"
sleep 2
if command -v pgrep >/dev/null 2>&1 && pgrep -f "^$installed "; then fail "the server still runs after it was removed"; fi
echo "PASS: $(uname -sm)"
