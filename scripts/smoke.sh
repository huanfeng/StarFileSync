#!/usr/bin/env bash
# 端到端冒烟：启动 wfs（Docker 镜像或宿主二进制），走完 setup→端点→仓库→任务→运行→快照，
# 最后用独立构建的 kopia CLI 连接仓库确认能看到快照。
# SMOKE_MODE=docker（默认，需先 make docker）| binary（使用 bin/wfs，需先 make build）
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
MODE="${SMOKE_MODE:-docker}"
PASS="smoke-password-123"
REPO_PASS="smoke-repo-pass"
NAME="wfs-smoke-$$"
TMP="$(mktemp -d)"
PORT="${SMOKE_PORT:-$((20000 + RANDOM % 20000))}"
BASE="http://127.0.0.1:$PORT"
JAR="$TMP/cookies"
PID=""

cleanup() {
  local rc=$?
  if [ "$MODE" = docker ]; then
    docker rm -f "$NAME" >/dev/null 2>&1 || true
  elif [ -n "$PID" ]; then
    kill "$PID" 2>/dev/null || true
    wait "$PID" 2>/dev/null || true
  fi
  rm -rf "$TMP"
  [ $rc -ne 0 ] && echo "SMOKE FAILED (rc=$rc)" >&2
  exit $rc
}
trap cleanup EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }

mkdir -p "$TMP/data" "$TMP/src/sub" "$TMP/repo"
echo "hello wfs" >"$TMP/src/a.txt"
echo "nested file" >"$TMP/src/sub/b.txt"
head -c 200000 /dev/urandom >"$TMP/src/c.bin"
chmod 755 "$TMP" "$TMP/src" "$TMP/src/sub"
chmod 644 "$TMP"/src/a.txt "$TMP"/src/sub/b.txt "$TMP"/src/c.bin

# 容器内/进程内看到的路径
if [ "$MODE" = docker ]; then
  SRC_PATH=/src; REPO_PATH=/repo
  # 以宿主 uid 运行，避免挂载目录里产生无法清理的他人属主文件
  docker run -d --name "$NAME" --user "$(id -u):$(id -g)" \
    -p "127.0.0.1:$PORT:8730" \
    -v "$TMP/data:/data" -v "$TMP/src:/src:ro" -v "$TMP/repo:/repo" \
    wind-filesync:dev >/dev/null
else
  SRC_PATH="$TMP/src"; REPO_PATH="$TMP/repo"
  [ -x "$ROOT/bin/wfs" ] || fail "缺少 bin/wfs，请先 make build"
  "$ROOT/bin/wfs" --data-dir "$TMP/data" --listen "127.0.0.1:$PORT" >"$TMP/wfs.log" 2>&1 &
  PID=$!
fi

curl_j() { # method path [json]
  local m=$1 p=$2 d=${3:-}
  if [ -n "$d" ]; then
    curl -fsS -b "$JAR" -c "$JAR" -X "$m" -H 'Content-Type: application/json' -d "$d" "$BASE$p"
  else
    curl -fsS -b "$JAR" -c "$JAR" -X "$m" "$BASE$p"
  fi
}
jget() { python3 -c 'import sys,json; d=json.load(sys.stdin); print(eval(sys.argv[1]))' "$1"; }

echo "== 等待服务就绪"
for i in $(seq 1 50); do
  curl -fsS "$BASE/api/setup/status" >/dev/null 2>&1 && break
  sleep 0.3
  [ "$i" = 50 ] && { [ "$MODE" = docker ] && docker logs "$NAME" || cat "$TMP/wfs.log"; fail "服务未就绪"; }
done

echo "== 前端与 API 404"
curl -fsS "$BASE/" | grep -qi '<html' || fail "/ 未返回 index.html"
curl -fsS "$BASE/tasks/abc" | grep -qi '<html' || fail "SPA 回退失败"
code=$(curl -s -o "$TMP/nf" -w '%{http_code}' "$BASE/api/nope")
[ "$code" = 404 ] && grep -q '"error"' "$TMP/nf" || fail "/api/nope 应为 404 JSON"

echo "== setup / 登录态"
[ "$(curl_j GET /api/setup/status | jget 'd["needsSetup"]')" = True ] || fail "应需要 setup"
curl_j POST /api/setup "{\"password\":\"$PASS\"}" >/dev/null
curl_j GET /api/endpoints >/dev/null || fail "setup 后应已登录"
curl_j POST /api/logout >/dev/null
code=$(curl -s -o /dev/null -w '%{http_code}' -b "$JAR" "$BASE/api/endpoints")
[ "$code" = 401 ] || fail "登出后应 401，实际 $code"
curl_j POST /api/login "{\"password\":\"$PASS\"}" >/dev/null

echo "== 端点 / 仓库 / 任务"
EP=$(curl_j POST /api/endpoints "{\"name\":\"local\",\"kind\":\"local\",\"path\":\"$REPO_PATH\"}" | jget 'd["id"]')
[ "$(curl_j POST "/api/endpoints/$EP/probe" | jget 'd["ok"]')" = True ] || fail "端点探测失败"
REPO=$(curl_j POST /api/repos "{\"name\":\"r1\",\"endpointId\":\"$EP\",\"subPath\":\"kopia\",\"password\":\"$REPO_PASS\",\"mode\":\"create\"}" | jget 'd["id"]')
TASK=$(curl_j POST /api/tasks "{\"name\":\"t1\",\"sourcePath\":\"$SRC_PATH\",\"targetRepoIds\":[\"$REPO\"],\"schedule\":{\"kind\":\"manual\"},\"excludes\":[],\"retention\":null,\"enabled\":true}" | jget 'd["id"]')

echo "== 运行任务"
curl_j POST "/api/tasks/$TASK/run" >/dev/null
st=""
for i in $(seq 1 60); do
  st=$(curl_j GET /api/status | jget "[x for x in d if x['taskId']=='$TASK'][0]['lastStatus']")
  [ -n "$st" ] && break
  sleep 0.5
done
[ "$st" = success ] || fail "任务状态应为 success，实际 '$st'"
SNAPS=$(curl_j GET "/api/repos/$REPO/snapshots" | jget 'len(d)')
[ "$SNAPS" -ge 1 ] || fail "API 未列出快照"
SNAP=$(curl_j GET "/api/repos/$REPO/snapshots" | jget 'd[0]["id"]')
curl_j GET "/api/repos/$REPO/snapshots/$SNAP/ls" | grep -q 'a.txt' || fail "快照浏览未见 a.txt"
curl -fsS -b "$JAR" "$BASE/api/repos/$REPO/recovery" | grep -q 'kopia repo connect' || fail "恢复信息缺失"

echo "== kopia CLI 兜底验证"
export KOPIA_CHECK_FOR_UPDATES=false
(cd "$(go env GOMODCACHE)/github.com/kopia/kopia@v0.23.1" && go build -o "$TMP/kopia" .)
"$TMP/kopia" repo connect filesystem --path "$TMP/repo/kopia" --password "$REPO_PASS" \
  --config-file "$TMP/k.config" --override-hostname=smoke --override-username=smoke >/dev/null
OUT=$("$TMP/kopia" snapshot list --all --config-file "$TMP/k.config" 2>&1)
echo "$OUT"
echo "$OUT" | grep -q "$SRC_PATH" || fail "kopia 未列出 $SRC_PATH 的快照"
"$TMP/kopia" repo disconnect --config-file "$TMP/k.config" >/dev/null 2>&1 || true

echo "SMOKE OK"
