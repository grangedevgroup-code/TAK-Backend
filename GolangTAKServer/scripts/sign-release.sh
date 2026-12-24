#!/bin/sh
# Signs SHA256SUMS with the key in RELEASE_SIGNING_KEY and checks the result against the built-in public key.
set -eu

VERSION="${1#golangtakserver-}"
VERSION="${VERSION#v}"
OUT="${2:-dist}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
[ -n "${RELEASE_SIGNING_KEY:-}" ] || { echo "RELEASE_SIGNING_KEY is not set, so the release cannot be signed" >&2; exit 1; }

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT INT TERM
umask 077
printf '%s\n' "$RELEASE_SIGNING_KEY" > "$WORK/key.pem"
{ printf 'golangtakserver %s\n' "$VERSION"; cat "$OUT/SHA256SUMS"; } > "$WORK/text"
openssl pkeyutl -sign -rawin -inkey "$WORK/key.pem" -in "$WORK/text" -out "$WORK/signature"

sed -n 's/.*releaseKey = "\([^"]*\)".*/\1/p' "$ROOT/internal/update/signature.go" | base64 -d > "$WORK/public.der"
openssl pkeyutl -verify -rawin -pubin -keyform DER -inkey "$WORK/public.der" -in "$WORK/text" -sigfile "$WORK/signature"

umask 022
base64 < "$WORK/signature" | tr -d '\n' > "$OUT/SHA256SUMS.sig"
printf 'signed SHA256SUMS for %s\n' "$VERSION"
