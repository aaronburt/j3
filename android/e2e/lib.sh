# Helpers shared by run.sh and update.sh, which set PKG, OUT and HERE first.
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
