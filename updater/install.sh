#!/usr/bin/env bash
# HugoPanel 在线更新助手安装脚本（在宿主机上以 root 运行）
#
#   sudo bash install.sh /opt/hugopanel            安装或升级
#   sudo bash install.sh --uninstall /opt/hugopanel 卸载
#
# 面板容器本身拿不到 docker.sock，只会在 state/update/request 写一行目标版本。
# 宿主机上的 systemd path 单元发现这个文件后启动一次 hugopanel-update.service，
# 由它拉取镜像、改写 .env 里的 WISH_TAG 并重启容器；启动失败会自动回滚。
set -Eeuo pipefail

LIB_DIR=/usr/local/lib/hugopanel
SCRIPT="$LIB_DIR/update.sh"
ENV_FILE=/etc/hugopanel-update.env
UNIT_DIR=/etc/systemd/system
PATH_UNIT=hugopanel-update.path
SERVICE_UNIT=hugopanel-update.service
DEFAULT_IMAGE=ghcr.io/shannoncheu/hugopanel

die() { echo "错误：$*" >&2; exit 1; }
info() { echo "==> $*"; }

usage() {
  echo "用法：sudo bash $0 [--uninstall] <docker compose 所在目录>"
  exit 2
}

MODE=install
if [ "${1:-}" = "--uninstall" ]; then
  MODE=uninstall
  shift
fi
[ $# -eq 1 ] || usage
[ "$(id -u)" -eq 0 ] || die "请用 root 运行（sudo bash $0 ...）"

DIR=$(cd -- "$1" 2>/dev/null && pwd -P) || die "目录不存在：$1"
[[ "$DIR" =~ ^/[A-Za-z0-9._/-]+$ ]] || die "目录路径只能包含字母、数字和 ._-/：$DIR"
UPDATE_DIR="$DIR/state/update"

if [ "$MODE" = uninstall ]; then
  info "停止并删除 systemd 单元"
  systemctl disable --now "$PATH_UNIT" 2>/dev/null || true
  systemctl stop "$SERVICE_UNIT" 2>/dev/null || true
  rm -f "$UNIT_DIR/$PATH_UNIT" "$UNIT_DIR/$SERVICE_UNIT" "$ENV_FILE" "$SCRIPT"
  rmdir "$LIB_DIR" 2>/dev/null || true
  systemctl daemon-reload
  if [ -d "$UPDATE_DIR" ] && [ ! -L "$UPDATE_DIR" ]; then
    rm -f -- "$UPDATE_DIR/agent.json" "$UPDATE_DIR/request"
  fi
  info "已卸载。面板里的「立即更新」按钮会提示需要安装更新助手。"
  exit 0
fi

for cmd in docker systemctl setpriv flock timeout stat install; do
  command -v "$cmd" >/dev/null 2>&1 || die "缺少命令：$cmd"
done
docker compose version >/dev/null 2>&1 || die "需要 Docker Compose v2（docker compose）"
docker compose up --help 2>/dev/null | grep -q -- '--wait' || die "Docker Compose 版本过旧，不支持 --wait，请先升级"
[ -d /run/systemd/system ] || die "当前系统没有运行 systemd"

COMPOSE_FOUND=
for f in compose.yaml compose.yml docker-compose.yaml docker-compose.yml; do
  [ -f "$DIR/$f" ] && COMPOSE_FOUND=$f && break
done
[ -n "$COMPOSE_FOUND" ] || die "$DIR 下没有找到 compose.yaml"
(cd "$DIR" && docker compose config --services 2>/dev/null | grep -qx panel) || die "compose 文件里没有名为 panel 的服务"

[ -L "$DIR/state" ] && die "$DIR/state 不能是符号链接"
if [ ! -d "$DIR/state" ]; then
  install -d -o 1000 -g 1000 -m 755 "$DIR/state"
fi
PUID=$(stat -c %u "$DIR/state")
PGID=$(stat -c %g "$DIR/state")
if [ "$PUID" -eq 0 ]; then
  echo "警告：$DIR/state 属于 root，面板容器（UID 1000）可能无法写入；按 1000:1000 处理" >&2
  PUID=1000
  PGID=1000
fi

[ -L "$UPDATE_DIR" ] && die "$UPDATE_DIR 不能是符号链接"
install -d -o "$PUID" -g "$PGID" -m 755 "$UPDATE_DIR"

# 从 compose 配置里推断镜像名（去掉标签），推断失败时使用默认镜像。
IMAGE=$( (cd "$DIR" && docker compose config --images panel 2>/dev/null | head -n1) || true)
IMAGE=${IMAGE%@*}
if [[ "${IMAGE##*/}" == *:* ]]; then
  IMAGE=${IMAGE%:*}
fi
[[ "$IMAGE" =~ ^[a-z0-9][a-z0-9._/:-]*$ ]] || IMAGE=$DEFAULT_IMAGE

info "安装更新脚本到 $SCRIPT"
install -d -m 755 "$LIB_DIR"
TMP_SCRIPT=$(mktemp "$LIB_DIR/.update.XXXXXX")
cat > "$TMP_SCRIPT" <<'UPDATE_SH'
#!/usr/bin/env bash
# 由 hugopanel-update.service 调用。所有对 state 目录的读写都以面板用户身份执行，
# 避免 root 跟随面板可控的符号链接。
# shellcheck disable=SC2016,SC2317
set -Eeuo pipefail
umask 022

: "${HUGOPANEL_DIR:?}" "${PUID:?}" "${PGID:?}"
IMAGE=${HUGOPANEL_IMAGE:-ghcr.io/shannoncheu/hugopanel}
DIR=$HUGOPANEL_DIR
UPDATE_DIR="$DIR/state/update"
REQ="$UPDATE_DIR/request"
ENV="$DIR/.env"
BAK="$DIR/.env.update-bak"

log() { echo "[hugopanel-update] $*"; }
as_panel() { setpriv --reuid="$PUID" --regid="$PGID" --clear-groups -- "$@"; }

exec 9>/run/lock/hugopanel-update.lock
if ! flock -n 9; then
  log "另一个更新正在进行，跳过"
  exit 0
fi

ID=
TARGET=
FROM=
FINISHED=0
ENV_CHANGED=0
write_status() {
  local state=$1 msg=$2
  case "$state" in success|failed|rolledback) FINISHED=1 ;; esac
  printf '{"id":"%s","state":"%s","target":"%s","from":"%s","message":"%s","time":%s}\n' \
    "$ID" "$state" "$TARGET" "$FROM" "$msg" "$(date +%s)" |
    as_panel sh -c 'set -e; t=$(mktemp "$1/.status.XXXXXX"); cat > "$t"; chmod 644 "$t"; mv -fT "$t" "$1/status.json"' sh "$UPDATE_DIR" ||
    log "写入状态失败：$state"
  log "$state: $msg"
}

# 脚本意外中断时（例如磁盘写满），恢复 .env 并告诉面板更新失败，避免界面一直停在「进行中」。
on_exit() {
  if [ "$FINISHED" = 0 ] && [ -n "$TARGET" ]; then
    if [ "$ENV_CHANGED" = 1 ]; then restore_env || true; fi
    write_status failed "更新脚本异常退出，请查看 journalctl -u hugopanel-update"
  fi
}
trap on_exit EXIT

# 读取请求（最多 200 字节，最多等 5 秒），读完立即删除，避免 path 单元反复触发。
REQ_AGE=$(as_panel stat -c %Y -- "$REQ" 2>/dev/null || echo "")
RAW=$(as_panel timeout 5 head -c 200 -- "$REQ" 2>/dev/null || true)
TARGET=$(printf '%s\n' "$RAW" | sed -n 1p | tr -d '[:space:]')
ID=$(printf '%s\n' "$RAW" | sed -n 2p | tr -d '[:space:]')
[[ "$ID" =~ ^[A-Za-z0-9]{8,64}$ ]] || ID=
if ! [[ "$TARGET" =~ ^[0-9a-f]{40}$ ]]; then
  as_panel rm -f -- "$REQ" 2>/dev/null || true
  TARGET=
  [ -n "$RAW" ] && write_status failed "更新请求无效"
  exit 0
fi
if [[ "$REQ_AGE" =~ ^[0-9]+$ ]] && [ $(( $(date +%s) - REQ_AGE )) -gt 600 ]; then
  as_panel rm -f -- "$REQ" 2>/dev/null || true
  write_status failed "更新请求已过期，请重新发起"
  exit 0
fi

cd "$DIR"
CID=$(docker compose ps -q panel 2>/dev/null | head -n1 || true)
if [ -n "$CID" ]; then
  FROM=$(docker inspect -f '{{index .Config.Labels "org.opencontainers.image.revision"}}' "$CID" 2>/dev/null || true)
fi
[[ "$FROM" =~ ^[0-9a-f]{40}$ ]] || FROM=

write_status pulling "正在拉取新镜像"
as_panel rm -f -- "$REQ" 2>/dev/null || true

if ! docker pull -q "$IMAGE:$TARGET"; then
  write_status failed "拉取镜像失败，请检查服务器网络"
  exit 1
fi
REV=$(docker image inspect -f '{{index .Config.Labels "org.opencontainers.image.revision"}}' "$IMAGE:$TARGET" 2>/dev/null || true)
if [ "$REV" != "$TARGET" ]; then
  write_status failed "镜像版本校验失败"
  exit 1
fi

# 备份并改写 .env 中的 WISH_TAG
HAD_ENV=0
restore_env() {
  if [ "$HAD_ENV" = 1 ]; then
    cp -p -- "$BAK" "$ENV"
  else
    rm -f -- "$ENV"
  fi
}
if [ -f "$ENV" ]; then
  HAD_ENV=1
  cp -p -- "$ENV" "$BAK"
fi
TMP_ENV=$(mktemp "$DIR/.env.XXXXXX")
if [ "$HAD_ENV" = 1 ]; then
  chmod --reference="$ENV" "$TMP_ENV"
  chown --reference="$ENV" "$TMP_ENV"
  awk -v tag="$TARGET" 'BEGIN{done=0} /^[[:space:]]*(export[[:space:]]+)?WISH_TAG=/{ if(!done){print "WISH_TAG=" tag; done=1}; next } {print} END{ if(!done) print "WISH_TAG=" tag }' "$ENV" > "$TMP_ENV"
else
  chmod 644 "$TMP_ENV"
  printf 'WISH_TAG=%s\n' "$TARGET" > "$TMP_ENV"
fi
mv -f -- "$TMP_ENV" "$ENV"
ENV_CHANGED=1

write_status starting "正在重启面板"
if docker compose up -d --pull never --wait --wait-timeout 180 panel; then
  write_status success "更新完成"
  # 只保留最近 3 个按提交号打标签的镜像，正在使用的镜像删除会失败，忽略即可。
  docker images "$IMAGE" --format '{{.Tag}}' 2>/dev/null |
    grep -E '^[0-9a-f]{40}$' | grep -vx "$TARGET" | tail -n +3 |
    while read -r tag; do docker rmi "$IMAGE:$tag" >/dev/null 2>&1 || true; done
  exit 0
fi

log "新版本未能通过健康检查，开始回滚"
docker compose logs --tail 80 panel 2>/dev/null || true
restore_env
if docker compose up -d --pull never --wait --wait-timeout 180 panel; then
  write_status rolledback "新版本启动失败，已自动回滚到原版本"
else
  write_status failed "更新失败，原版本也未能启动，请登录服务器检查"
fi
exit 1
UPDATE_SH
chmod 755 "$TMP_SCRIPT"
mv -f "$TMP_SCRIPT" "$SCRIPT"

info "写入配置 $ENV_FILE"
cat > "$ENV_FILE" <<EOF
HUGOPANEL_DIR=$DIR
PUID=$PUID
PGID=$PGID
HUGOPANEL_IMAGE=$IMAGE
EOF
chmod 644 "$ENV_FILE"

info "安装 systemd 单元"
cat > "$UNIT_DIR/$SERVICE_UNIT" <<EOF
[Unit]
Description=HugoPanel online update
After=docker.service
Requires=docker.service
StartLimitIntervalSec=60
StartLimitBurst=5

[Service]
Type=oneshot
EnvironmentFile=$ENV_FILE
ExecStart=$SCRIPT
TimeoutStartSec=900
Nice=5
EOF

cat > "$UNIT_DIR/$PATH_UNIT" <<EOF
[Unit]
Description=Watch HugoPanel update requests

[Path]
PathExists=$UPDATE_DIR/request
Unit=$SERVICE_UNIT

[Install]
WantedBy=multi-user.target
EOF

systemctl daemon-reload
systemctl enable "$PATH_UNIT" >/dev/null
systemctl restart "$PATH_UNIT"

# shellcheck disable=SC2016
printf '{"version":1,"installedAt":%s}\n' "$(date +%s)" |
  setpriv --reuid="$PUID" --regid="$PGID" --clear-groups -- sh -c 'set -e; t=$(mktemp "$1/.agent.XXXXXX"); cat > "$t"; chmod 644 "$t"; mv -fT "$t" "$1/agent.json"' sh "$UPDATE_DIR"

info "完成。镜像：$IMAGE，目录：$DIR"
echo "    以后在面板侧边栏点击版本号即可检查和安装更新。"
echo "    查看更新日志：journalctl -u $SERVICE_UNIT -e"
