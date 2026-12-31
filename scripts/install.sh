#!/bin/sh
# StarFileSync 一键安装 / 更新 / 卸载（Linux amd64、arm64，systemd）。
#   安装或更新: curl -fsSL https://raw.githubusercontent.com/huanfeng/StarFileSync/main/scripts/install.sh | sudo sh
#   指定版本:   ... | sudo sh -s -- --version 0.1.0
#   卸载:       ... | sudo sh -s -- uninstall [--purge]   （--purge 同时删除配置与任务，不影响已有的备份）
# 其它参数:
#   --listen 地址:端口   监听地址，仅首次安装有效；默认本机有内网 IP 时为 0.0.0.0:8730，否则为 127.0.0.1:8730
#   --mirror 前缀        GitHub 加速前缀，如 https://gh-proxy.com/
#   --force              有备份正在运行时也继续（运行会被中断，下次自动接着做）
# 重复执行即更新：保留配置和数据，新版本启动失败时自动恢复旧版本。
set -eu

REPO=huanfeng/StarFileSync
BIN=/usr/local/bin/starfilesync
ETC=/etc/starfilesync
DATA=/var/lib/starfilesync
UNIT=/etc/systemd/system/starfilesync.service
VERSION=${STARFILESYNC_VERSION:-}
MIRROR=${STARFILESYNC_MIRROR:-}
LISTEN=${STARFILESYNC_LISTEN:-}
# 自建下载源：其下直接放发布包与 SHA256SUMS，须同时指定版本
BASE_URL=${STARFILESYNC_BASE_URL:-}
FORCE=0 PURGE=0 ACTION=install

say() { printf '==> %s\n' "$*"; }
die() { printf '错误: %s\n' "$*" >&2; exit 1; }

while [ $# -gt 0 ]; do
  case "$1" in
    install|uninstall) ACTION=$1; shift; continue ;;
    --force) FORCE=1; shift; continue ;;
    --purge) PURGE=1; shift; continue ;;
    --version|--listen|--mirror) [ $# -ge 2 ] || die "$1 缺少参数值" ;;
    *) die "未知参数: $1" ;;
  esac
  case "$1" in
    --version) VERSION=$2 ;;
    --listen) LISTEN=$2 ;;
    --mirror) MIRROR=$2 ;;
  esac
  shift 2
done
VERSION=${VERSION#v}

# 当前监听地址对应的本机访问地址
local_url() {
  l=$(sed -n 's/^STARFILESYNC_LISTEN=//p' "$ETC/starfilesync.env" 2>/dev/null | tail -n1)
  l=${l:-127.0.0.1:8730}
  host=${l%:*}
  case "$host" in ''|0.0.0.0|'[::]') host=127.0.0.1 ;; esac
  printf 'http://%s:%s' "$host" "${l##*:}"
}

# 有备份正在运行时，更新或卸载会中断它
check_idle() {
  [ "$FORCE" = 0 ] && [ -r "$DATA/local-token" ] || return 0
  if curl -fsS --max-time 5 -H "Authorization: Bearer $(cat "$DATA/local-token")" "$(local_url)/api/status" 2>/dev/null |
    grep -q '"running":true'; then
    die "有任务正在运行，请等它完成后再试，或加 --force 强制继续"
  fi
}

main() {
  [ "$(uname -s)" = Linux ] || die "此脚本仅支持 Linux；Windows 请用 install.ps1"
  [ "$(id -u)" = 0 ] || die "请使用 root 运行（sudo）"
  if ! command -v systemctl >/dev/null 2>&1 || [ ! -d /run/systemd/system ]; then
    die "未检测到 systemd。请改用 Docker 部署，或直接运行发布包里的 starfilesync"
  fi
  for c in curl tar sha256sum; do command -v "$c" >/dev/null 2>&1 || die "缺少 $c，请先安装"; done
  if [ "$ACTION" = uninstall ]; then uninstall; else install_or_update; fi
}

uninstall() {
  check_idle
  say "停止并移除服务"
  systemctl disable --now starfilesync.service 2>/dev/null || true
  rm -f "$UNIT" "$BIN" "$BIN.old"
  systemctl daemon-reload
  if [ "$PURGE" = 1 ]; then
    rm -rf "$ETC" "$DATA"
    say "已卸载，并删除了配置与任务。存储位置上的备份没有改动"
  else
    say "已卸载。配置与任务保留在 $DATA 和 $ETC，重新安装后可继续使用"
  fi
}

fetch() { curl -fsSL --connect-timeout 10 --speed-limit 1024 --speed-time 20 -o "$1" "$2"; }

latest_version() {
  v=$(curl -fsSL --connect-timeout 10 --max-time 30 "https://api.github.com/repos/$REPO/releases/latest" 2>/dev/null |
    sed -n 's/.*"tag_name": *"v\([0-9.]*\)".*/\1/p' | head -n1) || v=
  if [ -z "$v" ]; then
    # /releases/latest 会重定向到 /releases/tag/v<版本>
    u=$(curl -fsSL --connect-timeout 10 -o /dev/null -w '%{url_effective}' "${MIRROR}https://github.com/$REPO/releases/latest") || u=
    v=${u##*/v}
  fi
  printf '%s' "$v"
}

is_private() {
  case "$1" in
    10.*|192.168.*|172.1[6-9].*|172.2[0-9].*|172.3[01].*) return 0 ;;
  esac
  return 1
}

lan_ip() {
  ip=$(ip -4 route get 1.1.1.1 2>/dev/null | sed -n 's/.* src \([0-9.]*\).*/\1/p' | head -n1) || ip=
  [ -n "$ip" ] || ip=$(hostname -I 2>/dev/null | awk '{print $1}') || ip=
  printf '%s' "$ip"
}

healthy() {
  i=0
  while [ $i -lt 30 ]; do
    if systemctl is-active --quiet starfilesync.service &&
      curl -fsS --max-time 3 "$(local_url)/api/setup/status" >/dev/null 2>&1; then
      return 0
    fi
    i=$((i + 1)); sleep 1
  done
  return 1
}

install_or_update() {
  case "$(uname -m)" in
    x86_64|amd64) ARCH=amd64 ;;
    aarch64|arm64) ARCH=arm64 ;;
    *) die "不支持的架构: $(uname -m)" ;;
  esac
  [ -n "$VERSION" ] || VERSION=$(latest_version)
  printf '%s' "$VERSION" | grep -qE '^[0-9]+\.[0-9]+\.[0-9]+$' || die "无法确定最新版本，请用 --version 指定"
  current=
  [ -x "$BIN" ] && current=$("$BIN" version 2>/dev/null) || true
  if [ "$current" = "$VERSION" ] && [ "$FORCE" = 0 ] && systemctl is-active --quiet starfilesync.service; then
    say "已是 $VERSION，无需更新"
    return 0
  fi

  NAME=starfilesync-$VERSION-linux-$ARCH
  GH=https://github.com/$REPO/releases/download/v$VERSION
  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT

  # 校验值只取自 GitHub，或你自己指定的镜像 / 下载源；内置的加速站只用来下载文件本身
  fetch "$tmp/SHA256SUMS" "${BASE_URL:-$GH}/SHA256SUMS" ||
    { [ -n "$MIRROR" ] && fetch "$tmp/SHA256SUMS" "$MIRROR$GH/SHA256SUMS"; } ||
    die "无法下载 $VERSION 的校验值。访问不了 GitHub 时可用 --mirror 指定你信任的加速前缀"
  want=$(awk -v n="$NAME.tar.gz" '$2 == n { print $1 }' "$tmp/SHA256SUMS")
  [ -n "$want" ] || die "$VERSION 没有适用于 $ARCH 的发布包"

  say "下载 StarFileSync $VERSION（$ARCH）"
  ok=0
  if [ -n "$BASE_URL" ]; then sources=$BASE_URL
  else sources="${MIRROR:+$MIRROR$GH} $GH https://gh-proxy.com/$GH https://ghproxy.net/$GH"; fi
  for src in $sources; do
    fetch "$tmp/pkg.tar.gz" "$src/$NAME.tar.gz" || continue
    [ "$(sha256sum "$tmp/pkg.tar.gz" | cut -d' ' -f1)" = "$want" ] && { ok=1; break; }
    echo "    校验不符，换下一个下载源" >&2
  done
  [ "$ok" = 1 ] || die "下载失败"
  tar -C "$tmp" -xzf "$tmp/pkg.tar.gz"
  pkg=$tmp/$NAME
  # 在安装目录里试跑：不少服务器的 /tmp 禁止执行程序
  trap 'rm -rf "$tmp" "$BIN.new"' EXIT
  mkdir -p "${BIN%/*}"
  install -m 0755 "$pkg/starfilesync" "$BIN.new"
  got=$("$BIN.new" version) || die "新版本无法在本机运行"
  [ "$got" = "$VERSION" ] || die "发布包自报版本为 $got，与 $VERSION 不符"

  check_idle

  mkdir -p "$ETC"
  chmod 0700 "$ETC"
  first=0
  if [ ! -f "$ETC/starfilesync.env" ]; then
    first=1
    if [ -z "$LISTEN" ]; then
      if is_private "$(lan_ip)"; then LISTEN=0.0.0.0:8730; else LISTEN=127.0.0.1:8730; fi
    fi
    (
      umask 077
      cat > "$ETC/starfilesync.env" <<ENV
# StarFileSync 配置。修改后执行 systemctl restart starfilesync
# 管理界面是明文 HTTP：只应开放给可信的内网，从公网访问请放在 HTTPS 反向代理或 VPN 后面。
STARFILESYNC_LISTEN=$LISTEN
STARFILESYNC_ADMIN_PASSWORD_FILE=$ETC/initial_password
#STARFILESYNC_NODE_NAME=
ENV
      # 已有数据（重新安装）时沿用原来的密码，不再生成
      if [ ! -f "$DATA/starfilesync.db" ]; then
        LC_ALL=C tr -dc 'A-HJ-NP-Za-km-z2-9' </dev/urandom 2>/dev/null | head -c 16 > "$ETC/initial_password" || true
        [ -s "$ETC/initial_password" ] || exit 1
      fi
    ) || die "生成初始密码失败"
  fi

  say "安装服务"
  [ -f "$BIN" ] && cp -p "$BIN" "$BIN.old"
  [ -f "$UNIT" ] && cp -p "$UNIT" "$tmp/old.service"
  # 用改名替换：正在运行的程序不能直接覆盖
  mv -f "$BIN.new" "$BIN"
  install -m 0644 "$pkg/starfilesync.service" "$UNIT"
  systemctl daemon-reload
  systemctl enable --quiet starfilesync.service
  systemctl restart starfilesync.service || true

  if ! healthy; then
    journalctl -u starfilesync -n 15 --no-pager >&2 2>/dev/null || true
    if [ -f "$BIN.old" ]; then
      mv -f "$BIN.old" "$BIN"
      [ -f "$tmp/old.service" ] && install -m 0644 "$tmp/old.service" "$UNIT"
      systemctl daemon-reload
      systemctl restart starfilesync.service || true
      die "新版本没能启动，已恢复到 ${current:-旧版本}"
    fi
    die "服务没能启动，日志见上（端口被占用时可修改 $ETC/starfilesync.env 里的 STARFILESYNC_LISTEN）"
  fi
  rm -f "$BIN.old"

  echo
  if [ -n "$current" ]; then say "已从 $current 更新到 $VERSION"; else say "StarFileSync $VERSION 已安装并启动"; fi
  listen=$(sed -n 's/^STARFILESYNC_LISTEN=//p' "$ETC/starfilesync.env" | tail -n1)
  case "$listen" in
    0.0.0.0:*|:*) echo "    管理界面: http://$(lan_ip):${listen##*:}" ;;
    127.*) echo "    管理界面: http://$listen（仅本机可访问；开放给内网请改 $ETC/starfilesync.env）" ;;
    *) echo "    管理界面: http://$listen" ;;
  esac
  if [ "$first" = 1 ] && [ -s "$ETC/initial_password" ]; then
    echo "    初始密码: $(cat "$ETC/initial_password")"
    echo "    登录后请在「系统设置」里修改，并删除 $ETC/initial_password"
  fi
  echo "    查看日志: journalctl -u starfilesync -f"
}

# 放在函数里最后执行：curl | sh 传输中断时不会只执行半个脚本
main
