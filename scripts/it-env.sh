#!/usr/bin/env bash
# 用 docker 启动 minio / webdav / samba 三个测试容器，并打印 export 语句。
# 用法：eval "$(scripts/it-env.sh up)"   清理：scripts/it-env.sh down
set -euo pipefail
S3_PORT=${WFS_IT_S3_PORT:-19000}
DAV_PORT=${WFS_IT_WEBDAV_PORT:-18080}
SMB_PORT=${WFS_IT_SMB_PORT:-14455}
cmd=${1:-up}

if [ "$cmd" = down ]; then
  docker rm -f wfs-it-minio wfs-it-webdav wfs-it-samba >/dev/null 2>&1 || true
  exit 0
fi

docker rm -f wfs-it-minio wfs-it-webdav wfs-it-samba >/dev/null 2>&1 || true

docker run -d --name wfs-it-minio -p "$S3_PORT:9000" \
  -e MINIO_ROOT_USER=wfsadmin -e MINIO_ROOT_PASSWORD=wfsadmin123 \
  minio/minio server /data >&2
docker run -d --name wfs-it-webdav -p "$DAV_PORT:80" \
  -e AUTH_TYPE=Basic -e USERNAME=wfs -e PASSWORD=wfspass \
  bytemark/webdav >&2
docker run -d --name wfs-it-samba -p "$SMB_PORT:445" \
  dperson/samba -u "wfs;wfspass" -s "share;/share;yes;no;no;wfs;wfs;wfs" -p >&2

# 等待 minio 就绪并创建 bucket（用 mc 容器）
for _ in $(seq 1 30); do
  curl -fs "http://127.0.0.1:$S3_PORT/minio/health/live" >/dev/null 2>&1 && break
  sleep 1
done
# bucket 由测试里的 Mkdir 创建（rclone 会建 bucket）
sleep 3

cat <<ENV
export WFS_IT_S3_ENDPOINT=http://127.0.0.1:$S3_PORT
export WFS_IT_S3_ACCESS_KEY=wfsadmin
export WFS_IT_S3_SECRET_KEY=wfsadmin123
export WFS_IT_S3_BUCKET=wfs-it
export WFS_IT_WEBDAV_URL=http://127.0.0.1:$DAV_PORT
export WFS_IT_WEBDAV_USER=wfs
export WFS_IT_WEBDAV_PASS=wfspass
export WFS_IT_SMB_HOST=127.0.0.1
export WFS_IT_SMB_PORT=$SMB_PORT
export WFS_IT_SMB_USER=wfs
export WFS_IT_SMB_PASS=wfspass
export WFS_IT_SMB_SHARE=share
ENV
