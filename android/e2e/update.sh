#!/usr/bin/env bash
# Updates the app on a running emulator twice, as a person would, from releases
# served by this machine (reached at 10.0.2.2). The first update goes through
# Android's permission (and its prompt, if it shows one); the second must
# install without either.
#
#   UPDATES=dir JAMMY_ACCESS_TOKEN=... android/e2e/update.sh
# where dir holds jammy-v1.0.apk, v1.1 and v1.2, signed with one key and built
# to look for releases at http://10.0.2.2:8099.
set -uo pipefail

PKG=dev.aaronburt.jammy
UPDATES=${UPDATES:?set UPDATES}
TOKEN=${JAMMY_ACCESS_TOKEN:?set JAMMY_ACCESS_TOKEN}
SERVER_URL=${SERVER_URL:-http://10.0.2.2:8080}
OUT=${OUT:-android-e2e-out}/update
HERE=$(cd "$(dirname "$0")" && pwd)
. "$HERE/lib.sh"

# publish N: make 1.N the newest release.
publish() {
	local apk="jammy-v1.$1.apk" base=http://10.0.2.2:8099
	(cd "$UPDATES" && sha256sum "$apk" >SHA256SUMS)
	printf '{"changes":[{"commit":"commit%s","subject":"Test change %s"}]}' "$1" "$1" >"$UPDATES/android.json"
	jq -n --arg tag "v1.$1" --arg apk "$apk" --arg base "$base" --argjson size "$(stat -c %s "$UPDATES/$apk")" \
		'{tag_name: $tag, assets: [$apk, "SHA256SUMS", "android.json" | {name: ., size: $size, browser_download_url: "\($base)/\(.)"}]}' \
		>"$UPDATES/latest.json"
}

installed() { adb shell dumpsys package "$PKG" | sed -n 's/.*versionName=//p' | head -1 | tr -d '\r'; }

# wait_version V SECONDS
wait_version() {
	local deadline=$((SECONDS + $2))
	while [ $SECONDS -lt $deadline ]; do
		[ "$(installed)" = "$1" ] && return 0
		sleep 2
	done
	return 1
}

python3 -m http.server 8099 --directory "$UPDATES" >"$OUT/releases.log" 2>&1 &
server=$!
trap 'kill "$server" 2>/dev/null' EXIT
publish 1

log "install 1.0 and sign in"
adb wait-for-device
adb shell settings put secure show_ime_with_hard_keyboard 1
adb shell settings put global hide_error_dialogs 1
sleep 10
adb uninstall "$PKG" >/dev/null 2>&1 || true
adb install "$UPDATES/jammy-v1.0.apk" || fail "install failed"
launch
wait_for "Sign in to Jammy" 90 || fail "no sign-in screen"
tap --text "Use an access key" || fail "no access key option"
sleep 1
fill 0 "$SERVER_URL"
fill 1 "$TOKEN"
tap --text "Sign in" --index -1 || fail "no Sign in button"

log "first update: Home offers it, Android asks"
wait_for "A new version of the app is ready" 90 || fail "1.1 was not offered"
shot offered
tap --text "Update" --index -1 || fail "no Update button"
wait_for "Allow installs" 30 || fail "not asked to allow installs"
shot needs-permission
tap --text "Allow installs" || fail "no Allow installs button"
wait_for "Allow from this source" 30 || fail "Android's install permission page did not open"
shot android-permission
tap --text "Allow from this source" || fail "no switch"
sleep 2
adb shell input keyevent 4
# Android lets an app update itself without a prompt, but not every build of
# it does: confirm if asked, and record which it was.
asked=no
deadline=$((SECONDS + 120))
while [ $SECONDS -lt $deadline ] && [ "$(installed)" != 1.1 ]; do
	if dump && python3 -I "$HERE/ui.py" has "$DUMP" "want to update this app"; then
		asked=yes
		shot android-confirm
		tap --text "Update" --index -1 || fail "no button to confirm"
		wait_version 1.1 90 || break
	fi
	sleep 2
done
[ "$(installed)" = 1.1 ] || fail "1.1 was not installed, still $(installed)"
log "Android asked to confirm the first update: $asked"
log "installed 1.1"

log "second update: no prompt"
publish 2
sleep 35 # Android asks again for a silent update that soon follows another.
launch
wait_for "A new version of the app is ready" 90 || fail "1.2 was not offered, or signed out by the update"
shot offered-again
tap --text "Update" --index -1 || fail "no Update button"
if ! wait_version 1.2 90; then
	shot no-silent-update
	fail "1.2 did not install by itself, still $(installed)"
fi
# The new version is listed before Android has finished replacing the old one,
# and an app opened then is closed again.
sleep 15
launch
wait_for "Ask Jammy anything" 60 || fail "not signed in after updating"
shot updated

adb logcat -d -t 1000 >"$OUT/logcat.txt" 2>&1
! grep -q 'FATAL EXCEPTION' "$OUT/logcat.txt" || fail "the app crashed during the update"
log "passed"
