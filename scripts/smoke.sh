#!/usr/bin/env bash
# 端到端冒烟：启动 starfilesync（Docker 镜像或宿主二进制），走完 setup→端点→仓库→任务→运行→快照，
# 最后用独立构建的 kopia CLI 连接仓库确认能看到快照。
# SMOKE_MODE=docker（默认，需先 make docker）| binary（使用 bin/starfilesync，需先 make build）
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
MODE="${SMOKE_MODE:-docker}"
PASS="smoke-password-123"
REPO_PASS="smoke-repo-pass"
NAME="starfilesync-smoke-$$"
TMP="$(mktemp -d)"
PORT="${SMOKE_PORT:-$((20000 + RANDOM % 20000))}"
BASE="http://127.0.0.1:$PORT"
JAR="$TMP/cookies"
PID=""
HOOK_PID=""

cleanup() {
  local rc=$?
  if [ "$MODE" = docker ]; then
    docker rm -f "$NAME" >/dev/null 2>&1 || true
  elif [ -n "$PID" ]; then
    kill "$PID" 2>/dev/null || true
    wait "$PID" 2>/dev/null || true
  fi
  if [ -n "$HOOK_PID" ]; then kill "$HOOK_PID" 2>/dev/null || true; wait "$HOOK_PID" 2>/dev/null || true; fi
  rm -rf "$TMP"
  [ $rc -ne 0 ] && echo "SMOKE FAILED (rc=$rc)" >&2
  exit $rc
}
trap cleanup EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }

mkdir -p "$TMP/data" "$TMP/src/sub" "$TMP/repo" "$TMP/msrc" "$TMP/mdst"
echo "hello starfilesync" >"$TMP/src/a.txt"
echo "nested file" >"$TMP/src/sub/b.txt"
head -c 200000 /dev/urandom >"$TMP/src/c.bin"
chmod 755 "$TMP" "$TMP/src" "$TMP/src/sub"
chmod 644 "$TMP"/src/a.txt "$TMP"/src/sub/b.txt "$TMP"/src/c.bin

# 容器内/进程内看到的路径
if [ "$MODE" = docker ]; then
  SRC_PATH=/src; REPO_PATH=/repo; MSRC_PATH=/msrc; MDST_PATH=/mdst
  HOOK_HOST=host.docker.internal; HOOK_BIND=0.0.0.0
  # 以宿主 uid 运行，避免挂载目录里产生无法清理的他人属主文件
  docker run -d --name "$NAME" --user "$(id -u):$(id -g)" \
    -p "127.0.0.1:$PORT:8730" \
    --add-host=host.docker.internal:host-gateway \
    -v "$TMP/data:/data" -v "$TMP/src:/src:ro" -v "$TMP/repo:/repo" \
    -v "$TMP/msrc:/msrc:ro" -v "$TMP/mdst:/mdst" \
    starfilesync:dev >/dev/null
else
  SRC_PATH="$TMP/src"; REPO_PATH="$TMP/repo"; MSRC_PATH="$TMP/msrc"; MDST_PATH="$TMP/mdst"
  HOOK_HOST=127.0.0.1; HOOK_BIND=127.0.0.1
  [ -x "$ROOT/bin/starfilesync" ] || fail "缺少 bin/starfilesync，请先 make build"
  "$ROOT/bin/starfilesync" --data-dir "$TMP/data" --listen "127.0.0.1:$PORT" >"$TMP/starfilesync.log" 2>&1 &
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
  [ "$i" = 50 ] && { [ "$MODE" = docker ] && docker logs "$NAME" || cat "$TMP/starfilesync.log"; fail "服务未就绪"; }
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

echo "== 本机目录浏览 / 草稿端点测试"
curl_j GET "/api/fs/local?path=$SRC_PATH" | grep -q '"sub"' || fail "fs/local 未列出 sub 目录"
[ "$(curl_j POST /api/endpoints/test "{\"name\":\"draft\",\"kind\":\"local\",\"path\":\"$REPO_PATH\"}" | jget 'd["ok"]')" = True ] || fail "草稿端点测试应 ok"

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

echo "== 完整性校验"
curl_j POST "/api/repos/$REPO/verify" >/dev/null
ok=""
for i in $(seq 1 60); do
  ok=$(curl_j GET /api/repos | jget "(lambda r: '' if r['busy'] or not r['lastVerify'] else r['lastVerify']['ok'])([x for x in d if x['id']=='$REPO'][0])")
  [ -n "$ok" ] && break
  sleep 0.5
done
[ "$ok" = True ] || fail "校验应通过，实际 '$ok'"

echo "== 多源任务：目录 + 单个文件"
XTASK=$(curl_j POST /api/tasks "{\"name\":\"x1\",\"sourcePaths\":[\"$SRC_PATH/sub\",\"$SRC_PATH/a.txt\"],\"targetRepoIds\":[\"$REPO\"],\"schedule\":{\"kind\":\"manual\"},\"excludes\":[],\"retention\":null,\"enabled\":true}" | jget 'd["id"]')
curl_j POST "/api/tasks/$XTASK/run" >/dev/null
for i in $(seq 1 60); do
  st=$(curl_j GET "/api/runs?task=$XTASK" | jget "d[0]['status']+':'+str(d[0]['files']) if d and d[0]['status']!='running' else ''")
  [ -n "$st" ] && break
  sleep 0.5
done
[ "$st" = success:2 ] || fail "多源任务应成功并包含 2 个文件，实际 '$st'"

echo "== kopia CLI 兜底验证"
export KOPIA_CHECK_FOR_UPDATES=false
(cd "$(go env GOMODCACHE)/github.com/kopia/kopia@v0.23.1" && go build -o "$TMP/kopia" .)
"$TMP/kopia" repo connect filesystem --path "$TMP/repo/kopia" --password "$REPO_PASS" \
  --config-file "$TMP/k.config" --override-hostname=smoke --override-username=smoke >/dev/null
OUT=$("$TMP/kopia" snapshot list --all --config-file "$TMP/k.config" 2>&1)
echo "$OUT"
echo "$OUT" | grep -q "$SRC_PATH" || fail "kopia 未列出 $SRC_PATH 的快照"
"$TMP/kopia" repo disconnect --config-file "$TMP/k.config" >/dev/null 2>&1 || true

# 等任务的运行记录数达到 $2 且最新一条已结束，输出其状态。
wait_run() { # taskId expectedRunCount
  local st=""
  for i in $(seq 1 120); do
    st=$(curl_j GET "/api/runs?task=$1" | jget "(lambda d: d[0]['status'] if len(d)>=$2 and d[0]['status']!='running' else '')(d)")
    [ -n "$st" ] && { echo "$st"; return 0; }
    sleep 0.5
  done
  echo "timeout"; return 1
}
count_files() { find "$1" -type f -not -path '*/.starfilesync-trash/*' | wc -l; }

echo "== 镜像：本机目录 → 本机目录"
for i in $(seq 1 100); do echo "file $i" >"$TMP/msrc/f$i.txt"; done
chmod 755 "$TMP/msrc" "$TMP/mdst"; chmod 644 "$TMP"/msrc/*.txt
MEP=$(curl_j POST /api/endpoints "{\"name\":\"mirror-dst\",\"kind\":\"local\",\"path\":\"$MDST_PATH\"}" | jget 'd["id"]')
MTASK=$(curl_j POST /api/tasks "{\"name\":\"m1\",\"mode\":\"mirror\",\"sourcePath\":\"$MSRC_PATH\",\"mirrorTargets\":[{\"endpointId\":\"$MEP\",\"subPath\":\"\"}],\"schedule\":{\"kind\":\"manual\"},\"excludes\":[],\"enabled\":true}" | jget 'd["id"]')
curl_j POST "/api/tasks/$MTASK/run" >/dev/null
st=$(wait_run "$MTASK" 1); [ "$st" = success ] || fail "首次镜像应为 success，实际 '$st'"
[ "$(count_files "$TMP/mdst")" = 100 ] || fail "镜像目标应有 100 个文件，实际 $(count_files "$TMP/mdst")"
cmp "$TMP/msrc/f7.txt" "$TMP/mdst/f7.txt" || fail "镜像内容不一致"

echo "== 镜像删除防护：删 60% 源文件 → blocked，目标不变"
for i in $(seq 1 60); do rm -f "$TMP/msrc/f$i.txt"; done
curl_j POST "/api/tasks/$MTASK/run" >/dev/null
st=$(wait_run "$MTASK" 2); [ "$st" = blocked ] || fail "删除 60% 后应为 blocked，实际 '$st'"
[ "$(count_files "$TMP/mdst")" = 100 ] || fail "blocked 后目标应保持 100 个文件，实际 $(count_files "$TMP/mdst")"
[ "$(curl_j GET /api/status | jget "[x for x in d if x['taskId']=='$MTASK'][0]['blocked']")" = True ] || fail "status.blocked 应为 true"

echo "== confirm → 目标同步"
curl_j POST "/api/tasks/$MTASK/confirm" >/dev/null
st=$(wait_run "$MTASK" 3); [ "$st" = success ] || fail "confirm 后应为 success，实际 '$st'"
[ "$(count_files "$TMP/mdst")" = 40 ] || fail "confirm 后目标应有 40 个文件，实际 $(count_files "$TMP/mdst")"
[ ! -e "$TMP/mdst/f1.txt" ] && [ -e "$TMP/mdst/f100.txt" ] || fail "confirm 后目标内容不对"

echo "== Webhook 通知"
cat >"$TMP/hook.py" <<'PY'
import sys
from http.server import BaseHTTPRequestHandler, HTTPServer
out = sys.argv[3]
class H(BaseHTTPRequestHandler):
    def do_POST(self):
        n = int(self.headers.get('Content-Length', 0))
        with open(out, 'ab') as f:
            f.write(self.rfile.read(n) + b'\n')
        self.send_response(200); self.end_headers(); self.wfile.write(b'ok')
    def log_message(self, *a): pass
HTTPServer((sys.argv[1], int(sys.argv[2])), H).serve_forever()
PY
HOOK_PORT=$((PORT + 1))
: >"$TMP/hook.log"
python3 "$TMP/hook.py" "$HOOK_BIND" "$HOOK_PORT" "$TMP/hook.log" &
HOOK_PID=$!
for i in $(seq 1 50); do # 轮询接收端端口就绪
  (exec 3<>"/dev/tcp/127.0.0.1/$HOOK_PORT") 2>/dev/null && break
  sleep 0.1
  [ "$i" = 50 ] && fail "Webhook 接收端未启动"
done
curl_j POST /api/notify/channels "{\"name\":\"hook\",\"kind\":\"webhook\",\"url\":\"http://$HOOK_HOST:$HOOK_PORT/hook\",\"mode\":\"every\",\"throttleMinutes\":0,\"digestAt\":\"\",\"notifyRecovery\":false,\"enabled\":true}" >/dev/null
# 备份任务的源目录不存在 → 运行失败
BAD=$(curl_j POST /api/tasks "{\"name\":\"bad\",\"sourcePath\":\"$SRC_PATH/no-such-dir\",\"targetRepoIds\":[\"$REPO\"],\"schedule\":{\"kind\":\"manual\"},\"excludes\":[],\"retention\":null,\"enabled\":true}" | jget 'd["id"]')
curl_j POST "/api/tasks/$BAD/run" >/dev/null
st=$(wait_run "$BAD" 1); [ "$st" = failed ] || fail "不存在的源应为 failed，实际 '$st'"
for i in $(seq 1 40); do [ -s "$TMP/hook.log" ] && break; sleep 0.5; done
[ -s "$TMP/hook.log" ] || fail "Webhook 接收端未收到通知"
python3 - "$TMP/hook.log" "$BAD" <<'PY' || fail "Webhook 请求体不符合预期"
import sys, json
bodies = [json.loads(l) for l in open(sys.argv[1]) if l.strip()]
b = bodies[0]
assert b["event"] == "run_finished", b
assert b["task"]["id"] == sys.argv[2] and b["task"]["name"] == "bad" and b["task"]["mode"] == "backup", b
assert b["target"]["kind"] == "repo", b
assert b["status"] == "failed", b
for k in ("message", "startedAt", "finishedAt", "files", "bytes", "errorCount"):
    assert k in b, (k, b)
PY

echo "SMOKE OK"
