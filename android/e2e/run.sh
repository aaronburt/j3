#!/usr/bin/env bash
# Drives the Jammy Android app on a running emulator against a Jammy stack on
# the host (reached at 10.0.2.2), and records screenshots plus layout metrics
# at several screen sizes with the keyboard open and closed. Run by
# .github/workflows/android-e2e.yml inside reactivecircus/android-emulator-runner.
#
#   APK=app-jammy-debug.apk JAMMY_ACCESS_TOKEN=... android/e2e/run.sh
#
# Always takes whatever screenshots it can. It fails if the app never reached
# Jammy's chat view, or if the page layout is wrong at any screen size.
set -uo pipefail

PKG=dev.aaronburt.jammy.debug
APK=${APK:?set APK}
TOKEN=${JAMMY_ACCESS_TOKEN:?set JAMMY_ACCESS_TOKEN}
SERVER_URL=${SERVER_URL:-http://10.0.2.2:8080}
OUT=${OUT:-android-e2e-out}
HERE=$(cd "$(dirname "$0")" && pwd)
DUMP="$OUT/ui.xml"
mkdir -p "$OUT/dumps"
: > "$OUT/metrics.jsonl"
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
	adb exec-out screencap -p > "$OUT/$name.png"
	dump && cp "$DUMP" "$OUT/dumps/$name.xml"
}

ime_shown() { adb shell dumpsys input_method 2>/dev/null | grep -q 'mInputShown=true'; }

# metrics LABEL: screen size, WebView bounds from the UI dump, and page
# metrics from DevTools, appended as one JSON line.
metrics() {
	local label=$1 size wv pid page
	size=$(adb shell wm size | tail -1 | sed 's/.*: //' | tr -d '\r')
	wv=$(python3 -I "$HERE/ui.py" webview "$DUMP" 2>/dev/null || echo "none")
	pid=$(adb shell pidof "$PKG" | tr -d '\r' | awk '{print $1}')
	page='{"error":"no pid"}'
	if [ -n "$pid" ]; then
		adb forward tcp:9222 "localabstract:webview_devtools_remote_$pid" >/dev/null 2>&1
		page=$(python3 "$HERE/cdp.py" 9222 "${CDP_MODE:-}" 2>>"$OUT/cdp.err" | tr -d '\n' || true)
		[ -n "$page" ] || page='{"error":"cdp failed"}'
	fi
	printf '{"label":"%s","screen":"%s","webview_bounds":"%s","ime_shown":%s,"page":%s}\n' \
		"$label" "$size" "$wv" "$(ime_shown && echo true || echo false)" "$page" | tee -a "$OUT/metrics.jsonl"
}

# dismiss_anr: a freshly restored emulator snapshot is slow for a while, and
# Android may put a "... isn't responding" dialog over the app. Tap Wait.
dismiss_anr() {
	if python3 -I "$HERE/ui.py" has "$DUMP" "isn't responding"; then
		echo "dismissing an ANR dialog"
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

# wait_chat SECONDS: wait for Jammy's chat view, i.e. a page with a text field
# (the composer) and no login form.
wait_chat() {
	local deadline=$((SECONDS + $1))
	while [ $SECONDS -lt $deadline ]; do
		if dump; then
			if ! python3 -I "$HERE/ui.py" has "$DUMP" "Access token" &&
				python3 -I "$HERE/ui.py" center "$DUMP" --class android.widget.EditText >/dev/null; then
				return 0
			fi
			dismiss_anr
		fi
		sleep 2
	done
	return 1
}

# tap_node ARGS...: tap the centre of the node ui.py finds in a fresh dump.
tap_node() {
	local xy
	dump || return 1
	xy=$(python3 -I "$HERE/ui.py" center "$DUMP" "$@") || return 1
	adb shell input tap $xy
}

# type_text TEXT: one character at a time, because the emulator drops
# characters when `input text` sends a whole string at once.
type_text() {
	local text=$1 i
	for ((i = 0; i < ${#text}; i++)); do
		adb shell input text "${text:i:1}"
		sleep 0.1
	done
}

# fill_field INDEX TEXT [verify]: tap the Nth text field and type into it. With
# verify=yes, check the field now shows TEXT and retype up to three times.
fill_field() {
	local index=$1 text=$2 verify=${3:-no} attempt
	for attempt in 1 2 3; do
		tap_node --class android.widget.EditText --index "$index" || { echo "no text field $index"; return 1; }
		if [ "$attempt" -gt 1 ]; then
			adb shell input keycombination 113 29 # Ctrl+A
			adb shell input keyevent 67 # Delete
		fi
		type_text "$text"
		[ "$verify" = yes ] || return 0
		dump && python3 -I "$HERE/ui.py" has "$DUMP" "$text" && return 0
		echo "field $index does not show the text yet (attempt $attempt)"
	done
	return 1
}

# foreground: bring the app to the front, keeping its process (and its
# in-memory session cookie) alive.
foreground() { adb shell monkey -p "$PKG" -c android.intent.category.LAUNCHER 1 >/dev/null 2>&1; }

launch() {
	adb shell am force-stop "$PKG"
	adb shell monkey -p "$PKG" -c android.intent.category.LAUNCHER 1 >/dev/null 2>&1
}

log "check the access token against the stack on the host"
code=$(curl -s -o /dev/null -w '%{http_code}' -X POST -H 'Content-Type: application/json' \
	-d "{\"token\":\"$TOKEN\"}" http://127.0.0.1:8080/api/auth/login)
echo "host login status: $code"

log "prepare emulator"
adb wait-for-device
adb shell settings put global window_animation_scale 0
adb shell settings put global transition_animation_scale 0
adb shell settings put global animator_duration_scale 0
adb shell settings put secure show_ime_with_hard_keyboard 1
adb shell settings put global hide_error_dialogs 1
adb shell am broadcast -a android.intent.action.CLOSE_SYSTEM_DIALOGS >/dev/null
adb shell am wait-for-broadcast-idle 2>/dev/null || true
sleep 10 # let a restored snapshot settle
adb shell wm user-rotation lock 0
# Each CI run signs with a fresh debug key, so drop any copy left in the AVD.
adb uninstall "$PKG" >/dev/null 2>&1 || true
adb install -r -g "$APK" || { echo "install failed"; exit 1; }
adb shell getprop ro.build.version.release | sed 's/^/android /'
adb shell wm size; adb shell wm density

log "onboarding: point the app at $SERVER_URL"
launch
wait_for "Server URL" 60 || echo "onboarding screen not found"
shot onboarding
fill_field 1 "$SERVER_URL" yes || echo "could not enter the server URL"
adb shell input keyevent 4 # hide the keyboard
shot onboarding-filled
tap_node --text "Save & Connect" || echo "no Save & Connect button"

log "login"
if wait_for "Access token" 60; then
	shot login
	fill_field 0 "$TOKEN" || echo "could not enter the token"
	shot login-token-typed
	adb shell input keyevent 66 # Enter submits the form
	sleep 4
	shot login-submitted
	if ! wait_chat 20; then
		echo "Enter did not log in, tapping Sign in"
		tap_node --text "Sign in" || echo "no Sign in button"
	fi
else
	echo "login page not found"
	shot login-missing
fi

chat_ok=false
if wait_chat 60; then
	chat_ok=true
else
	echo "chat view not found"
fi

layout_ok=true

# check_layout NAME: the page's .app container must fill the viewport and the
# composer must sit at its bottom. This is what broke when the WebView had no
# layout size and the page got a zero-height initial containing block.
check_layout() {
	local result
	result=$(tail -n 1 "$OUT/metrics.jsonl" | python3 -I -c '
import json, sys
d = json.load(sys.stdin)
p = d.get("page", {})
app, comp, ih = p.get("app"), p.get("composer"), p.get("innerHeight")
if not (app and comp and ih):
    print("no page metrics")
elif app["height"] < 0.9 * ih:
    print("app container is %dpx tall in a %dpx viewport" % (app["height"], ih))
elif comp["top"] + comp["height"] > ih + 2 or comp["top"] < ih / 2:
    print("composer at %dpx is not at the bottom of the %dpx viewport" % (comp["top"], ih))
')
	if [ -n "$result" ]; then
		echo "LAYOUT FAIL ($1): $result"
		layout_ok=false
	else
		echo "layout ok ($1)"
	fi
}

# pass SIZE_LABEL: chat, keyboard open, keyboard closed again.
pass() {
	local name=$1
	log "$name"
	foreground
	sleep 3
	wait_chat 60 || echo "chat view not found at $name"
	sleep 2
	shot "$name-chat"
	metrics "$name chat"
	check_layout "$name"
	tap_node --class android.widget.EditText --index -1 || echo "no composer" # the composer is the last text field
	for _ in 1 2 3 4 5 6 7 8 9 10; do ime_shown && break; sleep 1; done
	sleep 1
	shot "$name-keyboard-open"
	metrics "$name keyboard open"
	adb shell input keyevent 4 # Back hides the keyboard
	sleep 2
	shot "$name-keyboard-closed"
	metrics "$name keyboard closed"
}

pass phone-1080x2400
adb shell wm size 720x1280; adb shell wm density 320
pass small-360x640dp
adb shell wm size 1600x2560; adb shell wm density 240
pass tablet-800x1280dp
adb shell wm size reset; adb shell wm density reset

log "landscape"
adb shell wm user-rotation lock 1
sleep 2
adb shell dumpsys window | grep -m1 -E 'mCurrentRotation|rotation=' || true
pass phone-landscape
adb shell wm user-rotation lock 0

log "restart: is the session still there after the process is killed?"
launch
if wait_chat 30; then logged_in=true; else logged_in=false; fi
shot after-restart
printf '{"label":"restart after force-stop","logged_in":%s}\n' "$logged_in" | tee -a "$OUT/metrics.jsonl"

adb shell dumpsys window windows 2>/dev/null | grep -E 'mFrame|Window #' | head -20 > "$OUT/windows.txt" || true
adb logcat -d -t 300 > "$OUT/logcat.txt" 2>&1 || true

$chat_ok && $layout_ok
