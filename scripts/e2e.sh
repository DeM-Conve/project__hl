#!/bin/sh
# End-to-end test with real Docker: two homelabs on one Docker, both with an app called
# static-site (from examples/), each on its own proxy port. It runs
#   init --yes -> up --wait -> status REACH -> curl (10 times each) -> a broken base path and its
#   fix -> environment.X checked inside the container -> remove + sync -> a moved homelab -> down
#
#   scripts/e2e.sh                         build hl from this checkout and run
#   HL_E2E_BIN=/path/to/hl scripts/e2e.sh  test that binary instead
#
# Settings (environment): HL_E2E_PORT (default 18093; the second homelab uses it + 1),
# HL_E2E_NAME (default hle2e; the homelabs are named <it>-a and <it>-b), HL_E2E_KEEP=1 keeps
# the temp folder. Needs docker with compose v2.24+, curl, and the nginx:1.27-alpine image
# (pulled if missing).
#
# Isolation: everything lives in a new temp folder (XDG_CONFIG_HOME too, so your default
# homelab isn't changed), and every Docker object it makes is named hl-<name>-a-... or
# hl-<name>-b-...; it refuses to start if such objects exist already, and on exit removes only
# those.
set -eu

PORT_A=${HL_E2E_PORT:-18093}
PORT_B=$((PORT_A + 1))
TAG=${HL_E2E_NAME:-hle2e}
NAME_A=$TAG-a
NAME_B=$TAG-b
REPO=$(cd "$(dirname "$0")/.." && pwd)

fail() { printf 'FAIL: %s\n' "$*" >&2; exit 1; }
step() { printf '\n==> %s\n' "$*"; }
ok() { printf 'ok: %s\n' "$*"; }

command -v docker >/dev/null 2>&1 || fail "docker not found"
command -v curl >/dev/null 2>&1 || fail "curl not found"
docker info >/dev/null 2>&1 || fail "Docker isn't running (docker info failed)"

# Docker objects of this run: names start with hl-<name>-a- / hl-<name>-b-.
ours() {
	for n in "$NAME_A" "$NAME_B"; do
		docker ps -aq --filter "name=^hl-$n-" | sed 's/^/container /'
		docker network ls -q --filter "name=^hl-$n-" | sed 's/^/network /'
		docker volume ls -q --filter "name=^hl-$n-" | sed 's/^/volume /'
	done
}
[ -z "$(ours)" ] || fail "Docker objects named hl-$NAME_A-*/hl-$NAME_B-* exist already; pick another HL_E2E_NAME"

TMP=$(mktemp -d "${TMPDIR:-/tmp}/hl-e2e.XXXXXX")
LAB_A=$TMP/lab-a
LAB_B=$TMP/lab-b
LAB_B2=$TMP/moved/lab-b
export XDG_CONFIG_HOME="$TMP/xdg"
unset HL_HOME
if [ "$(uname -s)" = Darwin ]; then
	# hl keeps its default-homelab note under ~/Library on macOS; keep docker's own config.
	export DOCKER_CONFIG="${DOCKER_CONFIG:-$HOME/.docker}"
	export HOME="$TMP/home"
	mkdir -p "$HOME"
fi

cleanup() {
	code=$?
	set +e
	for lab in "$LAB_A" "$LAB_B" "$LAB_B2"; do
		[ -f "$lab/hl.yml" ] && "$HL" --home "$lab" down >/dev/null 2>&1
	done
	ours | while read -r kind id; do
		case $kind in
		container) docker rm -f "$id" >/dev/null ;;
		network) docker network rm "$id" >/dev/null ;;
		volume) docker volume rm "$id" >/dev/null ;;
		esac
	done
	left=$(ours)
	[ -z "$left" ] || printf 'warning: left behind:\n%s\n' "$left" >&2
	if [ "${HL_E2E_KEEP:-0}" = 1 ]; then
		printf 'kept %s\n' "$TMP"
	else
		rm -rf "$TMP"
	fi
	if [ "$code" = 0 ]; then printf '\nPASS\n'; else printf '\nFAILED (exit %s)\n' "$code" >&2; fi
}
HL=${HL_E2E_BIN:-}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

if [ -z "$HL" ]; then
	step "build hl"
	(cd "$REPO" && go build -o "$TMP/hl" ./cmd/hl)
	HL=$TMP/hl
fi
"$HL" version --short

hl_a() { "$HL" --home "$LAB_A" "$@"; }
hl_b() { "$HL" --home "$LAB_B" "$@"; }

# set_name gives a fresh hl.yml its `name:` (init has no flag for it).
set_name() {
	sed "s/^# name: .*/name: $2/" "$1/hl.yml" >"$1/hl.yml.new" && mv "$1/hl.yml.new" "$1/hl.yml"
	grep -q "^name: $2\$" "$1/hl.yml" || fail "couldn't set name: in $1/hl.yml"
}

# get_url URL: prints "<http code> <body>" on one line.
get_url() { curl -s -m 5 -w ' %{http_code}' "$1" | tr '\n' ' ' | awk '{ print $NF, $0 }'; }

# expect10 URL TEXT: 10 GETs, each 200 with TEXT in the body.
expect10() {
	i=0
	while [ $i -lt 10 ]; do
		got=$(get_url "$1")
		case $got in
		"200 "*"$2"*) ;;
		*) fail "GET $1 (try $((i + 1))): want 200 with '$2', got: $(printf '%s' "$got" | cut -c1-200)" ;;
		esac
		i=$((i + 1))
	done
	ok "$1 answered 200 with '$2' 10/10 times"
}

step "two copies of examples/, each static-site with its own page"
mkdir -p "$TMP/code-a" "$TMP/code-b"
cp -R "$REPO/examples/static-site" "$REPO/examples/base-path-app" "$TMP/code-a/"
cp -R "$REPO/examples/static-site" "$TMP/code-b/"
printf '<p>e2e-marker-%s</p>\n' "$NAME_A" >>"$TMP/code-a/static-site/site/index.html"
printf '<p>e2e-marker-%s</p>\n' "$NAME_B" >>"$TMP/code-b/static-site/site/index.html"
# B's static-site also gets a named volume (in an extra compose file, the example stays as it
# is), so the moved homelab below has data to carry.
cat >"$TMP/code-b/static-site/e2e.yml" <<'EOF'
services:
  web:
    volumes:
      - e2edata:/srv/e2e
volumes:
  e2edata:
EOF

step "init --yes (homelab A: static-site + base-path-app; homelab B: static-site)"
"$HL" init "$LAB_A" --projects "$TMP/code-a" --port "$PORT_A" --yes
set_name "$LAB_A" "$NAME_A"
"$HL" init "$LAB_B" --projects "$TMP/code-b" --port "$PORT_B" --yes
set_name "$LAB_B" "$NAME_B"
hl_b set static-site compose=compose.yml,e2e.yml
hl_a config check
hl_b config check

step "up --wait"
hl_a up --wait
hl_b up --wait

step "status: REACH"
st=$(hl_a status)
printf '%s\n' "$st"
printf '%s\n' "$st" | grep -E '^static-site +up 1/1 .* ok 200 ' >/dev/null || fail "A: static-site isn't 'ok 200'"
# base-path-app without its base path: its links point at /, outside /base-path-app.
printf '%s\n' "$st" | grep -E '^base-path-app .*links leave /base-path-app' >/dev/null ||
	fail "A: base-path-app's broken base path isn't reported"
hl_b status | grep -E '^static-site +up 1/1 .* ok 200 ' >/dev/null || fail "B: static-site isn't 'ok 200'"
ok "status says ok 200, and names the broken base path"

step "same app name in two homelabs: each proxy serves its own"
expect10 "http://127.0.0.1:$PORT_A/static-site/" "e2e-marker-$NAME_A"
expect10 "http://127.0.0.1:$PORT_B/static-site/" "e2e-marker-$NAME_B"

step "fix the base path (env -> the app's own BASE_PATH setting), check REACH again"
# shellcheck disable=SC2016 # ${HL_PREFIX} is for hl, not this shell
hl_a set base-path-app env.BASE_PATH_APP_BASE_PATH='${HL_PREFIX}'
hl_a up base-path-app --wait
hl_a status | grep -E '^base-path-app +up 1/1 .* ok 200 ' >/dev/null || fail "A: base-path-app still not ok after the fix"
case $(get_url "http://127.0.0.1:$PORT_A/base-path-app/") in
*'/base-path-app/style.css'*) ok "base-path-app links under its prefix" ;;
*) fail "base-path-app's page doesn't link /base-path-app/style.css" ;;
esac

step "environment.X reaches the container (hl compose <app> exec)"
# shellcheck disable=SC2016 # ${HL_URL} is for compose, not this shell
hl_a set static-site environment.E2E_GREETING=hello 'environment.E2E_URL=${HL_URL}'
hl_a up static-site --wait
got=$(hl_a compose static-site exec -T web printenv E2E_GREETING)
[ "$got" = hello ] || fail "E2E_GREETING in the container: '$got'"
got=$(hl_a compose static-site exec -T web printenv E2E_URL)
[ "$got" = "http://localhost:$PORT_A/static-site" ] || fail "E2E_URL in the container: '$got'"
ok "E2E_GREETING=hello, E2E_URL=$got"

step "remove + sync doesn't add it again"
hl_a remove base-path-app
grep -q 'base-path-app' "$LAB_A/hl.yml" || fail "remove didn't add base-path-app to ignore:"
hl_a sync --yes
hl_a status | grep -q '^base-path-app ' && fail "sync added base-path-app back"
[ -z "$(docker ps -aq --filter "name=^hl-$NAME_A-base-path-app-")" ] || fail "base-path-app's container still exists"
ok "base-path-app stays removed after sync"

step "a moved homelab starts again (down, mv, up) and keeps its data"
hl_b compose static-site exec -T web sh -c 'echo kept > /srv/e2e/marker'
hl_b down
mkdir -p "$(dirname "$LAB_B2")"
mv "$LAB_B" "$LAB_B2"
"$HL" --home "$LAB_B2" up --wait
expect10 "http://127.0.0.1:$PORT_B/static-site/" "e2e-marker-$NAME_B"
got=$("$HL" --home "$LAB_B2" compose static-site exec -T web cat /srv/e2e/marker)
[ "$got" = kept ] || fail "data after the move: '$got'"
ok "the volume points at the moved data folder (marker: $got)"
expect10 "http://127.0.0.1:$PORT_A/static-site/" "e2e-marker-$NAME_A"

step "down"
hl_a down
"$HL" --home "$LAB_B2" down
for n in "$NAME_A" "$NAME_B"; do
	[ -z "$(docker ps -aq --filter "name=^hl-$n-")" ] || fail "containers of hl-$n- still exist after down"
done
ok "no containers left"
