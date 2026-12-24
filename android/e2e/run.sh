#!/usr/bin/env bash
# Drives the Jammy Android app on a running emulator against a Jammy stack on
# the host (reached at 10.0.2.2) and takes screenshots. It needs no model key:
# it covers sign-in, the tabs, opening a chat, settings pages and forms, creating
# a username and password, the
# sandbox around a pinned app's page and staying signed in after the app is
# killed. Run by .github/workflows/android-e2e.yml.
#
#   APK=app-release.apk JAMMY_ACCESS_TOKEN=... android/e2e/run.sh
set -uo pipefail

PKG=dev.aaronburt.jammy
APK=${APK:?set APK}
TOKEN=${JAMMY_ACCESS_TOKEN:?set JAMMY_ACCESS_TOKEN}
SERVER_URL=${SERVER_URL:-http://10.0.2.2:8080}
# The same server as this script reaches it.
HOST_URL=${HOST_URL:-http://127.0.0.1:8080}
OUT=${OUT:-android-e2e-out}
HERE=$(cd "$(dirname "$0")" && pwd)
# Outside OUT, which is uploaded: it holds a session.
COOKIES=$(mktemp)

. "$HERE/lib.sh"

# api METHOD PATH [curl args...]: a signed-in request from this machine.
api() {
	curl -fsS -b "$COOKIES" -X "$1" "$HOST_URL/$2" "${@:3}"
}

log "pin a probe page on the server"
curl -fsS -c "$COOKIES" -o /dev/null "$HOST_URL/api/auth/login" --data "{\"token\":\"$TOKEN\"}" || fail "could not sign in to the server"
upload=$(api POST api/uploads -F "file=@$HERE/probe.html;type=text/html" | sed -n 's/.*"path":"\([^"]*\)".*/\1/p')
app_id=$(api POST api/apps --data "{\"name\":\"Probe\",\"path\":\"$upload\"}" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
[ -n "$app_id" ] || fail "could not pin the probe page"

log "prepare emulator"
adb wait-for-device
adb shell settings put secure show_ime_with_hard_keyboard 1
adb shell settings put global hide_error_dialogs 1
sleep 10 # let a restored snapshot settle
# Each run signs with a fresh key, so drop any copy left in the AVD.
adb uninstall "$PKG" >/dev/null 2>&1 || true
adb install -r "$APK" || fail "install failed"

log "sign in"
launch
wait_for "Sign in to Jammy" 90 || fail "no sign-in screen"
shot sign-in
# A new server has no username yet, so sign in with the access key.
tap --text "Use an access key" || fail "no access key option"
sleep 1
fill 0 "$SERVER_URL"
fill 1 "$TOKEN"
tap --text "Sign in" --index -1 || fail "no Sign in button"
wait_for "Ask Jammy anything" 60 || fail "sign-in did not reach Home"
sleep 3
dump && python3 -I "$HERE/ui.py" has "$DUMP" "Connecting" && fail "the live connection did not open"
shot home

log "tabs"
for tab in Goals Activity Home Chats; do
	tap --text "$tab" --index -1 || fail "no $tab tab"
	sleep 2
	shot "tab-$tab"
done

log "new chat"
tap --desc "New chat" || fail "no New chat button"
wait_for "Message Jammy" 30 || fail "the new chat did not open"
tap --class android.widget.EditText || fail "no composer"
for _ in 1 2 3 4 5 6 7 8 9 10; do ime_shown && break; sleep 1; done
sleep 1
shot chat-keyboard-open
hide_keyboard
adb shell input keyevent 4 # back to the list
wait_for "New chat" 30 || fail "Back did not return to the list"

log "settings"
tap --text "Home" --index -1 || fail "no Home tab"
sleep 2
tap --desc "Settings" || fail "no Settings button"
wait_for "Models and providers" 30 || fail "settings did not open"
shot settings
# The stack is new, so this creates the sign-in with the access key.
tap --text "Account and security" || fail "no account row"
wait_for "Create sign-in" 30 || fail "the account page did not load"
fill 0 "e2e"
fill 1 "correcthorsebattery"
fill 2 "correcthorsebattery"
fill 3 "$TOKEN"
tap --text "Create sign-in" || fail "no Create sign-in button"
wait_for "Tap to turn on" 30 || fail "the sign-in was not created"
shot account
tap --text "Authenticator codes" || fail "no codes row"
wait_for "Turn on authenticator codes" 30 || fail "no password prompt"
shot account-password
tap --text "Cancel" || fail "no Cancel button"
wait_for "Tap to turn on" 30 || fail "the password prompt did not close"
adb shell input keyevent 4 # back to the list
wait_for "Models and providers" 30 || fail "Back did not return to the settings list"
tap --text "Models and providers" || fail "no settings list"
wait_for "Default model" 30 || fail "the models page did not load"
shot settings-models
tap --text "Add provider" || fail "no Add provider button"
wait_for "API key" 30 || fail "the provider form did not open"
shot settings-provider-form
tap --text "Cancel" || fail "no Cancel button"
wait_for "Default model" 30 || fail "the provider form did not close"
adb shell input keyevent 4 # back to the list
wait_for "Models and providers" 30 || fail "Back did not return to the settings list"
tap --desc "Back" || fail "no Back button"
wait_for "Ask Jammy anything" 30 || fail "Back did not return to Home"

log "a pinned app's page is sandboxed"
wait_for "Probe" 30 || fail "the pinned app is not listed"
tap --text "Probe" || fail "could not open the pinned app"
wait_for "tried to leave" 60 || fail "the page's script did not run"
sleep 3
shot app-page
for expected in "origin is null" "storage blocked" "fetch blocked" "socket blocked"; do
	python3 -I "$HERE/ui.py" has "$DUMP" "$expected" || fail "sandbox: expected '$expected'"
done
python3 -I "$HERE/ui.py" has "$DUMP" "in your browser?" && fail "the page left without a tap"

tap --text "Save tick" || fail "no button in the page"
saved=
for _ in $(seq 1 20); do
	api GET "api/apps/$app_id/page" | grep -q '"ticked":true' && saved=1 && break
	sleep 1
done
[ -n "$saved" ] || fail "what the page saved did not reach the server"

tap --text "Leave page" || fail "no link in the page"
wait_for "Open this link in your browser?" 20 || fail "a tapped link was not offered"
shot app-link
tap --text "Cancel" || fail "no Cancel button"
wait_for "Save tick" 20 || fail "the page is gone after cancelling"
tap --desc "Back" || fail "no Back button"
wait_for "Probe" 20 || fail "Back did not return Home"

log "still signed in after the process is killed?"
launch
wait_for "Ask Jammy anything" 60 || fail "asked to sign in again after a restart"
shot after-restart

adb logcat -d -t 500 >"$OUT/logcat.txt" 2>&1
! grep -q 'FATAL EXCEPTION' "$OUT/logcat.txt" || fail "the app crashed during the run"
log "passed"
