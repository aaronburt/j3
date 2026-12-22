#!/usr/bin/env bash
# Creates the permanent key that signs Jammy's Android releases, keeps a backup
# of it on this device and stores it in the repository's Actions secrets.
# Android only installs an update signed with the same key as the installed app,
# so losing this key means uninstalling once more.
#
#   bash android-signing-key.sh                  create a new key
#   bash android-signing-key.sh --restore FILE   upload a backed-up key again
#
# Runs on Linux, macOS, Windows (in Git Bash) or a phone (in Termux). Needs
# openssl and the GitHub CLI.
set -euo pipefail

repo=${JAMMY_REPO:-aaronburt/j3}
name=jammy-signing-key.p12

die() { echo "error: $*" >&2; exit 1; }

case ${1:-} in
  "") restore="" ;;
  --restore) restore=${2:-}; [ -f "$restore" ] || die "usage: $0 --restore FILE" ;;
  *) die "usage: $0 [--restore FILE]" ;;
esac

for tool in openssl gh base64; do
  command -v "$tool" >/dev/null || die "$tool is not installed (in Termux: pkg install openssl-tool gh)"
done

# Settle where the backup goes before there is a key to lose.
if [ -z "$restore" ]; then
  if [ -n "${TERMUX_VERSION:-}" ]; then
    dir=$HOME/storage/downloads
    [ -d "$dir" ] || die "run termux-setup-storage, allow access, then run this again"
  else
    dir=$HOME
  fi
  backup=$dir/$name
  [ ! -e "$backup" ] || die "$backup already exists. Upload it with --restore, or move it away first."
fi

gh auth status -h github.com >/dev/null 2>&1 || gh auth login -h github.com -p https -w
secrets=$(gh secret list -R "$repo") || die "cannot read the secrets of $repo"

umask 077
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

if [ -n "$restore" ]; then
  read -rsp "Password for $restore: " KEYSTORE_PASSWORD
  echo
  export KEYSTORE_PASSWORD
  openssl pkcs12 -in "$restore" -passin env:KEYSTORE_PASSWORD -noout ||
    die "wrong password, or not a signing key backup"
  keystore=$restore
else
  if grep -q '^ANDROID_KEYSTORE_BASE64[[:space:]]' <<<"$secrets"; then
    die "$repo already has a signing key. A new one would force an uninstall; use --restore with your backup instead."
  fi
  # Windows builds of openssl end lines with a carriage return.
  KEYSTORE_PASSWORD=$(openssl rand -hex 16 | tr -d '\r\n')
  export KEYSTORE_PASSWORD
  # Git Bash would rewrite "/CN=Jammy" into a Windows path, so turn that off
  # here and pass only relative file names.
  (cd "$work" && MSYS_NO_PATHCONV=1 openssl req -x509 -newkey rsa:3072 -sha256 \
    -days 10950 -nodes -subj "/CN=Jammy" -keyout key.pem -out cert.pem 2>/dev/null) ||
    die "openssl could not create the key"
  openssl pkcs12 -export -inkey "$work/key.pem" -in "$work/cert.pem" -name jammy \
    -passout env:KEYSTORE_PASSWORD -out "$work/$name"
  # The backup is written first, so the secrets can never hold the only copy.
  cp "$work/$name" "$backup"
  keystore=$backup
  cat <<MSG

Backup:   $backup
Password: $KEYSTORE_PASSWORD

Save the password and a copy of the file in your password manager now.
Neither can be read back from GitHub.

MSG
fi

# Values go over stdin so they never show up in the process list.
base64 <"$keystore" | tr -d '\n' | gh secret set ANDROID_KEYSTORE_BASE64 -R "$repo"
printf %s "$KEYSTORE_PASSWORD" | gh secret set ANDROID_KEYSTORE_PASSWORD -R "$repo"
printf %s jammy | gh secret set ANDROID_KEY_ALIAS -R "$repo"
printf %s "$KEYSTORE_PASSWORD" | gh secret set ANDROID_KEY_PASSWORD -R "$repo"

echo "Done. Releases of $repo are now signed with this key."
