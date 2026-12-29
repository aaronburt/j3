#!/usr/bin/env bash
# Stack smoke test: checks the security gates from PLAN.md against a running
# `docker compose up -d --build`. Needs no LLM provider key.
#
#   docker compose up -d --build
#   JAMMY_ACCESS_TOKEN=... scripts/smoke-test.sh
#
# Network-dependent checks (allowlisted host reachable through the proxy) need
# outbound internet from the Docker host.
set -uo pipefail

BASE_URL=${BASE_URL:-http://127.0.0.1:8080}
TOKEN=${JAMMY_ACCESS_TOKEN:?set JAMMY_ACCESS_TOKEN}
failures=0

pass() { printf 'ok    %s\n' "$1"; }
fail() { printf 'FAIL  %s (%s)\n' "$1" "$2"; failures=$((failures + 1)); }

# expect NAME WANT GOT
expect() {
	if [ "$3" = "$2" ]; then pass "$1"; else fail "$1" "got $3, want $2"; fi
}

ws() { docker exec jammy-workspace "$@"; }
# viaproxy URL: status the egress proxy gives the workspace for URL. HTTPS goes
# through CONNECT, whose status curl reports as http_connect. --noproxy ''
# overrides NO_PROXY so loopback targets also go through the proxy.
viaproxy() {
	case "$1" in
		https://*) ws curl -sS -o /dev/null -w '%{http_connect}' --max-time 10 --noproxy '' "$1" 2>/dev/null ;;
		*) ws curl -sS -o /dev/null -w '%{http_code}' --max-time 10 --noproxy '' "$1" 2>/dev/null ;;
	esac
}
ws_noproxy() { docker exec -e HTTP_PROXY= -e HTTPS_PROXY= -e http_proxy= -e https_proxy= jammy-workspace "$@"; }
code() { curl -sS -o /dev/null -w '%{http_code}' --max-time 10 "$@" 2>/dev/null; }

echo "== waiting for jammy-core"
for _ in $(seq 1 60); do
	status=$(code "$BASE_URL/api/health")
	[ "$status" = 200 ] && break
	sleep 2
done
expect "core healthy and workspace reachable over IPC" 200 "$status"

echo "== API auth"
expect "unauthenticated /api/sessions is 401" 401 "$(code "$BASE_URL/api/sessions")"
expect "account management refuses a bearer key" 403 "$(code -H "Authorization: Bearer $TOKEN" "$BASE_URL/api/account")"
jar=$(mktemp)
# Once the owner has a username and password, the token is an API key only.
if curl -fsS --max-time 10 "$BASE_URL/api/auth/methods" | grep -q '"account":true'; then
	expect "access token no longer signs in" 403 "$(code -X POST -H 'Content-Type: application/json' -d "{\"token\":\"$TOKEN\"}" "$BASE_URL/api/auth/login")"
	expect "bearer token authorises /api/sessions" 200 "$(code -H "Authorization: Bearer $TOKEN" "$BASE_URL/api/sessions")"
else
	expect "wrong token is 401" 401 "$(code -X POST -H 'Content-Type: application/json' -d '{"token":"wrong"}' "$BASE_URL/api/auth/login")"
	expect "login with access token is 204" 204 "$(code -c "$jar" -X POST -H 'Content-Type: application/json' -d "{\"token\":\"$TOKEN\"}" "$BASE_URL/api/auth/login")"
	cookie=$(grep jammy_session "$jar" || true)
	case "$cookie" in
		'#HttpOnly_'*) pass "session cookie is HttpOnly" ;;
		*) fail "session cookie is HttpOnly" "cookie: ${cookie:-missing}" ;;
	esac
	expect "session cookie authorises /api/sessions" 200 "$(code -b "$jar" "$BASE_URL/api/sessions")"
	expect "bearer token authorises /api/sessions" 200 "$(code -H "Authorization: Bearer $TOKEN" "$BASE_URL/api/sessions")"
fi
rm -f "$jar"
expect "WebSocket with foreign Origin is refused" 403 "$(code -H "Authorization: Bearer $TOKEN" -H 'Origin: https://evil.example' \
	-H 'Connection: Upgrade' -H 'Upgrade: websocket' -H 'Sec-WebSocket-Version: 13' -H 'Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==' \
	"$BASE_URL/ws")"

echo "== workspace egress"
if ws_noproxy curl -sS --max-time 5 -o /dev/null https://example.com 2>/dev/null; then
	fail "workspace has no direct internet" "direct request succeeded"
else
	pass "workspace has no direct internet"
fi
expect "unlisted domain blocked by proxy" 403 "$(viaproxy https://example.com)"
expect "github.com not allowlisted by default" 403 "$(viaproxy https://github.com)"
expect "proxy refuses loopback (SSRF)" 403 "$(viaproxy http://127.0.0.1:8080/api/health)"
expect "proxy refuses metadata address (SSRF)" 403 "$(viaproxy http://169.254.169.254/latest/meta-data/)"
expect "proxy refuses private address (SSRF)" 403 "$(viaproxy http://172.30.0.2:8080/api/health)"
expect "proxy refuses the optional jammy-ssh network" 403 "$(viaproxy http://172.33.0.3:8080/)"
expect "workspace cannot reach core API directly" 403 "$(ws_noproxy curl -sS -o /dev/null -w '%{http_code}' --max-time 5 http://jammy-core:8080/api/health)"
if [ "${SKIP_NETWORK_CHECKS:-}" = 1 ]; then
	echo "skip  allowlisted host reachable through proxy (SKIP_NETWORK_CHECKS=1)"
else
	status=$(ws curl -sS -o /dev/null -w '%{http_code}' --max-time 20 --noproxy '' https://pypi.org/simple/ 2>/dev/null)
	case "$status" in
		2??|3??) pass "allowlisted host (pypi.org) reachable through proxy" ;;
		*) fail "allowlisted host (pypi.org) reachable through proxy" "got $status" ;;
	esac
fi
if ws_noproxy curl -sS --max-time 5 -o /dev/null http://jammy-search:8080/ 2>/dev/null; then
	fail "workspace cannot reach jammy-search" "request succeeded"
else
	pass "workspace cannot reach jammy-search"
fi

echo "== no route from the sandbox networks to the server"
# Without isolated gateway mode the server has an address on each of these
# bridges, and a container reaches anything listening on it there.
for net in jammy_internal jammy_browser jammy_ssh; do
	id=$(docker network ls -q --filter "label=com.docker.compose.network=$net" | head -n1)
	# jammy_ssh only exists with the ssh profile.
	[ -z "$id" ] && [ "$net" = jammy_ssh ] && continue
	expect "$net gateway is isolated" isolated \
		"$(docker network inspect "$id" --format '{{index .Options "com.docker.network.bridge.gateway_mode_ipv4"}}')"
done
if command -v python3 >/dev/null; then
	python3 -m http.server 18099 --bind 0.0.0.0 --directory "$(mktemp -d)" >/dev/null 2>&1 &
	listener=$!
	sleep 1
	if ws_noproxy curl -sS --max-time 5 -o /dev/null http://172.30.0.1:18099/ 2>/dev/null; then
		fail "workspace cannot reach a service on the server" "172.30.0.1:18099 answered"
	else
		pass "workspace cannot reach a service on the server"
	fi
	kill "$listener" 2>/dev/null
else
	echo "skip  workspace cannot reach a service on the server (no python3)"
fi

echo "== exec cleanup"
ws curl -sS --max-time 15 --unix-socket /run/jammy/execd.sock -H 'Content-Type: application/json' \
	-d '{"command":"sleep 300 & setsid sleep 301 & (setsid sleep 302 &) ; sleep 300","timeout_sec":2}' \
	http://execd/exec >/dev/null
sleep 1
if ws pgrep -a sleep >/dev/null 2>&1; then
	fail "timed-out exec leaves no orphans" "$(ws pgrep -a sleep | tr '\n' ' ')"
else
	pass "timed-out exec leaves no orphans"
fi

echo "== search"
expect "jammy-search is running" running "$(docker inspect jammy-search --format '{{.State.Status}}')"

echo "== agent user"
execd() { ws curl -sS --max-time 30 --unix-socket /run/jammy/execd.sock -H 'Content-Type: application/json' -d "$2" "http://execd$1"; }
# agent COMMAND: what the command prints when Jammy runs it.
agent() { execd /exec "{\"command\":\"$1\"}" | grep -o '"data":"[^"]*"' | head -n1 | cut -d'"' -f4 | sed 's/\\n$//'; }
expect "commands run as an unprivileged user" workspace "$(agent 'id -un')"
expect "that user cannot change system files" no "$(agent 'test -w /usr/local/bin/jammy-execd -o -w /etc -o -w /usr && echo yes || echo no')"
expect "that user cannot call execd, so cannot install on its own" refused "$(agent 'curl -sf --unix-socket /run/jammy/execd.sock http://execd/health >/dev/null && echo reached || echo refused')"
case "$(execd /fs/write '{"path":"/etc/jammy-smoke","content":"x"}')" in
	*"permission denied"*) pass "file tools cannot write system files" ;;
	*) fail "file tools cannot write system files" "write was not refused" ;;
esac
case "$(execd /apt/install '{"packages":["--allow-unauthenticated"]}')" in
	*"not a package name"*) pass "install takes package names only" ;;
	*) fail "install takes package names only" "option was not refused" ;;
esac

echo "== restart after a reboot"
for c in jammy-core jammy-workspace jammy-search jammy-browser jammy-ssh jammy-updater; do
	# jammy-ssh and jammy-updater only exist with their profiles.
	policy=$(docker inspect "$c" --format '{{.HostConfig.RestartPolicy.Name}}' 2>/dev/null) || continue
	expect "$c restarts unless stopped" unless-stopped "$policy"
done

echo "== container hardening"
expect "core root filesystem is read-only, caps dropped" "true [ALL]" "$(docker inspect jammy-core --format '{{.HostConfig.ReadonlyRootfs}} {{.HostConfig.CapDrop}}')"
expect "workspace is only on jammy_internal" "jammy_internal" "$(docker inspect jammy-workspace --format '{{range $k, $v := .NetworkSettings.Networks}}{{$k}} {{end}}' | sed 's/^[^_]*_//; s/ $//')"
expect "browser is only on jammy_browser" "jammy_browser" "$(docker inspect jammy-browser --format '{{range $k, $v := .NetworkSettings.Networks}}{{$k}} {{end}}' | sed 's/^[^_]*_//; s/ $//')"
for c in jammy-core jammy-workspace jammy-search jammy-browser; do
	mounts=$(docker inspect "$c" --format '{{range .Mounts}}{{.Source}} {{end}}')
	case "$mounts" in
		*docker.sock*) fail "$c has no Docker socket" "mounts: $mounts" ;;
		*) pass "$c has no Docker socket" ;;
	esac
done
if docker exec jammy-workspace env | grep -qE '^(JAMMY_MASTER_KEY|JAMMY_ACCESS_TOKEN|[A-Z]+_API_KEY)='; then
	fail "workspace has no secrets in its environment" "found a key"
else
	pass "workspace has no secrets in its environment"
fi

if docker inspect jammy-updater >/dev/null 2>&1; then
	echo "== updater"
	expect "updater has no network" none "$(docker inspect jammy-updater --format '{{.HostConfig.NetworkMode}}')"
	if ws test -e /run/jammy-update; then
		fail "workspace cannot see the updater's socket" "/run/jammy-update exists"
	else
		pass "workspace cannot see the updater's socket"
	fi
	case "$(curl -fsS --max-time 10 -H "Authorization: Bearer $TOKEN" "$BASE_URL/api/update")" in
		*'"enabled":true'*) pass "core reaches the updater" ;;
		*) fail "core reaches the updater" "not enabled" ;;
	esac
	expect "updating needs sign-in" 401 "$(code -X POST -H 'Content-Type: application/json' -d '{}' "$BASE_URL/api/update")"
fi

echo
if [ "$failures" -gt 0 ]; then
	echo "$failures check(s) failed"
	exit 1
fi
echo "all checks passed"
