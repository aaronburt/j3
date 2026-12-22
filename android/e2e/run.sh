#!/usr/bin/env bash
# Drives the Jammy Android app on a running emulator against a Jammy stack on
# the host (reached at 10.0.2.2) and takes screenshots. It needs no model key:
# it covers sign-in, the tabs, a settings page, opening a chat and staying signed in after the
# app is killed. Run by .github/workflows/android-e2e.yml.
#
#   APK=app-release.apk JAMMY_ACCESS_TOKEN=... android/e2e/run.sh
set -uo pipefail

PKG=dev.aaronburt.jammy
APK=${APK:?set APK}
TOKEN=${JAMMY_ACCESS_TOKEN:?set JAMMY_ACCESS_TOKEN}
SERVER_URL=${SERVER_URL:-http://10.0.2.2:8080}
OUT=${OUT:-android-e2e-out}
HERE=$(cd "$(dirname "$0")" && pwd)
DUMP="$OUT/ui.xml"
mkdir -p "$OUT/dumps"
step=0

log() { printf '== %s\n' "$*"; }

dump() {
	for _ in 1 2 3 4 5; do
		if adb shell uiautomator dump /sdcard/ui.xml 2>&1 | grep -q 'dumped to'; then
			adb pull /sdcard/ui.xml "$DUMP" >/dev/null 2>&1 && return 0
		fi
		sleep 1
	done
	return 1
}

# shot NAME: screenshot plus UI dump, numbered so they sort in the order taken.
shot() {
	step=$((step + 1))
	local name
	name=$(printf '%02d-%s' "$step" "$1")
	adb exec-out screencap -p >"$OUT/$name.png"
	dump && cp "$DUMP" "$OUT/dumps/$name.xml"
}

fail() {
	echo "FAIL: $*"
	shot failure
	adb logcat -d -t 500 >"$OUT/logcat.txt" 2>&1
	grep -A20 'FATAL EXCEPTION' "$OUT/logcat.txt"
	exit 1
}

ime_shown() { adb shell dumpsys input_method 2>/dev/null | grep -q 'mInputShown=true'; }
hide_keyboard() { ime_shown && adb shell input keyevent 4 && sleep 1; }

# A freshly restored emulator snapshot is slow for a while, and Android may put
# a "... isn't responding" dialog over the app. Tap Wait.
dismiss_anr() {
	if python3 -I "$HERE/ui.py" has "$DUMP" "isn't responding"; then
		local xy
		xy=$(python3 -I "$HERE/ui.py" center "$DUMP" --text "Wait") && adb shell input tap $xy
		sleep 2
	fi
}

# wait_for SUBSTRING SECONDS: wait until some node's text or description has it.
wait_for() {
	local deadline=$((SECONDS + $2))
	while [ $SECONDS -lt $deadline ]; do
		if dump; then
			python3 -I "$HERE/ui.py" has "$DUMP" "$1" && return 0
			dismiss_anr
		fi
		sleep 2
	done
	return 1
}

# tap ARGS...: tap the centre of the node ui.py finds in a fresh dump.
tap() {
	local xy
	dump || return 1
	xy=$(python3 -I "$HERE/ui.py" center "$DUMP" "$@") || return 1
	adb shell input tap $xy
}

# fill INDEX TEXT: tap the Nth text field and type one character at a time,
# because the emulator drops characters when sent a whole string.
fill() {
	local i
	tap --class android.widget.EditText --index "$1" || fail "no text field $1"
	sleep 1
	for ((i = 0; i < ${#2}; i++)); do
		adb shell input text "${2:i:1}"
		sleep 0.1
	done
	hide_keyboard
}

launch() {
	adb shell am force-stop "$PKG"
	adb shell monkey -p "$PKG" -c android.intent.category.LAUNCHER 1 >/dev/null 2>&1
}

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
fill 0 "$SERVER_URL"
fill 1 "$TOKEN"
tap --text "Sign in" --index -1 || fail "no Sign in button"
wait_for "New chat" 60 || fail "sign-in did not reach the chat list"
sleep 3
dump && python3 -I "$HERE/ui.py" has "$DUMP" "Connecting" && fail "the live connection did not open"
shot chats

log "tabs"
for tab in Approvals Jobs More Chats; do
	tap --text "$tab" --index -1 || fail "no $tab tab"
	sleep 2
	shot "tab-$tab"
done

log "settings"
tap --text "More" --index -1 || fail "no More tab"
sleep 2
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
tap --text "Chats" --index -1 || fail "no Chats tab"
sleep 2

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

log "still signed in after the process is killed?"
launch
wait_for "New chat" 60 || fail "asked to sign in again after a restart"
shot after-restart

adb logcat -d -t 500 >"$OUT/logcat.txt" 2>&1
! grep -q 'FATAL EXCEPTION' "$OUT/logcat.txt" || fail "the app crashed during the run"
log "passed"
