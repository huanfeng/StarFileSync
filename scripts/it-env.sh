#!/usr/bin/env bash
# 用 docker 启动 minio / webdav / samba 三个测试容器，并打印 export 语句。
# 用法：eval "$(scripts/it-env.sh up)"   清理：scripts/it-env.sh down
set -euo pipefail
S3_PORT=${STARFILESYNC_IT_S3_PORT:-19000}
DAV_PORT=${STARFILESYNC_IT_WEBDAV_PORT:-18080}
SMB_PORT=${STARFILESYNC_IT_SMB_PORT:-14455}
cmd=${1:-up}

if [ "$cmd" = down ]; then
  docker rm -f starfilesync-it-minio starfilesync-it-webdav starfilesync-it-samba >/dev/null 2>&1 || true
  exit 0
fi

docker rm -f starfilesync-it-minio starfilesync-it-webdav starfilesync-it-samba >/dev/null 2>&1 || true

docker run -d --name starfilesync-it-minio -p "$S3_PORT:9000" \
  -e MINIO_ROOT_USER=starfilesyncadmin -e MINIO_ROOT_PASSWORD=starfilesyncadmin123 \
  minio/minio server /data >&2
docker run -d --name starfilesync-it-webdav -p "$DAV_PORT:80" \
  -e AUTH_TYPE=Basic -e USERNAME=starfilesync -e PASSWORD=starfilesyncpass \
  bytemark/webdav >&2
docker run -d --name starfilesync-it-samba -p "$SMB_PORT:445" \
  dperson/samba -u "starfilesync;starfilesyncpass" -s "share;/share;yes;no;no;starfilesync;starfilesync;starfilesync" -p >&2

# 等待 minio 就绪并创建 bucket（用 mc 容器）
for _ in $(seq 1 30); do
  curl -fs "http://127.0.0.1:$S3_PORT/minio/health/live" >/dev/null 2>&1 && break
  sleep 1
done
# bucket 由测试里的 Mkdir 创建（rclone 会建 bucket）
sleep 3

cat <<ENV
export STARFILESYNC_IT_S3_ENDPOINT=http://127.0.0.1:$S3_PORT
export STARFILESYNC_IT_S3_ACCESS_KEY=starfilesyncadmin
export STARFILESYNC_IT_S3_SECRET_KEY=starfilesyncadmin123
export STARFILESYNC_IT_S3_BUCKET=starfilesync-it
export STARFILESYNC_IT_WEBDAV_URL=http://127.0.0.1:$DAV_PORT
export STARFILESYNC_IT_WEBDAV_USER=starfilesync
export STARFILESYNC_IT_WEBDAV_PASS=starfilesyncpass
export STARFILESYNC_IT_SMB_HOST=127.0.0.1
export STARFILESYNC_IT_SMB_PORT=$SMB_PORT
export STARFILESYNC_IT_SMB_USER=starfilesync
export STARFILESYNC_IT_SMB_PASS=starfilesyncpass
export STARFILESYNC_IT_SMB_SHARE=share
ENV
