#!/usr/bin/env bash
# Run from any directory; all Docker operations target this project's instance.
set -euo pipefail
umask 077
project=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)
backup_dir="${HOME}/.local/state/infra-expiry/backups"
keep=14
while (($#)); do
  case "$1" in
    --dir) [[ $# -ge 2 && -n "$2" ]] || { echo '缺少 --dir 路径' >&2; exit 2; }; backup_dir=$2; shift 2 ;;
    --keep) [[ $# -ge 2 ]] || { echo '缺少 --keep 数量' >&2; exit 2; }; keep=$2; shift 2 ;;
    --help) echo '用法：scripts/backup.sh [--dir 私有备份目录] [--keep 14]'; exit 0 ;;
    *) echo "未知参数：$1" >&2; exit 2 ;;
  esac
done
[[ "$keep" =~ ^[0-9]+$ ]] || { echo '--keep 必须是非负整数，0 表示保留全部' >&2; exit 2; }
command -v docker >/dev/null || { echo '未找到 Docker' >&2; exit 1; }
lock_dir="$project/.backup-script.lock"
if ! mkdir "$lock_dir" 2>/dev/null; then
  echo "已有备份脚本运行；如果之前进程意外终止，请确认后移除 $lock_dir" >&2
  exit 1
fi
compose=(env -u APP_IMAGE -u APP_VERSION -u APP_PORT -u APP_BIND_ADDRESS
  -u PUBLIC_ORIGIN -u TRUSTED_PROXIES -u OPERATOR_USERNAME -u OPERATOR_PASSWORD -u BUSINESS_TIMEZONE
  -u JOBS_WORKERS -u JOBS_MAX_PENDING -u ALLOW_PRIVATE_NETWORKS -u DNS_PROXY_URL -u GOMEMLIMIT
  -u COMPOSE_PROJECT_NAME -u COMPOSE_ENV_FILES -u COMPOSE_DISABLE_ENV_FILE
  docker compose --env-file "$project/.env" --project-directory "$project" -f "$project/compose.yaml")
maintenance=("${compose[@]}" -f "$project/compose.maintenance.yaml")
restore_needed=0
cleanup() {
  code=$?
  trap - EXIT INT TERM
  if ((restore_needed)); then
    echo '正在恢复应用运行并等待健康检查…' >&2
    if ! "${compose[@]}" start --wait --wait-timeout 45 app >&2; then
      echo '恢复应用运行失败，请执行 docker compose start app 并检查日志' >&2
      code=1
    fi
  fi
  rmdir "$lock_dir" || code=1
  exit "$code"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
mkdir -p "$backup_dir"
backup_dir=$(cd "$backup_dir" && pwd -P)
running_id=$("${compose[@]}" ps -q --status running app)
if [[ -n "$running_id" ]]; then
  restore_needed=1
  echo '正在短暂停止应用，生成完整备份…' >&2
  "${compose[@]}" stop app >&2
fi
BACKUP_DIR="$backup_dir" "${maintenance[@]}" run --rm --no-deps app backup --output-dir /backup --keep "$keep"
echo "完整备份已保存到：$backup_dir" >&2
