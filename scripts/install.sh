#!/usr/bin/env bash
# Standalone installer. Never source .env or change Docker host configuration.
set -euo pipefail
umask 077
repository=mengdebiao/infra-expiry
version=0.2.4
destination="${HOME}/infra-expiry"
name=infra-expiry
port=8081
bind=127.0.0.1
origin=
build=0
build_proxy=
stage=
die() { echo "$*" >&2; exit 1; }
usage() {
  cat <<'HELP'
用法：install.sh [--build] [--dir 安装目录] [--name 实例名]
                  [--port 8081] [--bind 127.0.0.1] [--origin https://expiry.example.com]
                  [--version 0.2.4] [--repository owner/infra-expiry]
                  [--build-proxy http://host.docker.internal:7890]
默认拉取版本镜像；源码目录中 --build 在本机构建。初始随机密码写入安装目录 .env。
重复执行保留已有配置与数据。升级使用备份后修改 APP_IMAGE 再拉取的流程。
HELP
}
while (($#)); do
  case "$1" in
    --help) usage; exit 0 ;;
    --build) build=1; shift ;;
    --dir|--name|--port|--bind|--origin|--version|--repository|--build-proxy)
      [[ $# -ge 2 && -n "$2" ]] || die "缺少 $1 的值"
      case "$1" in
        --dir) destination=$2 ;; --name) name=$2 ;; --port) port=$2 ;;
        --bind) bind=$2 ;; --origin) origin=$2 ;; --version) version=$2 ;; --repository) repository=$2 ;;
        --build-proxy) build_proxy=$2 ;;
      esac
      shift 2 ;;
    *) die "未知参数：$1" ;;
  esac
done
[[ "$name" =~ ^[a-z0-9][a-z0-9_-]{0,62}$ ]] || die '实例名只允许小写字母、数字、下划线和横线'
[[ "$port" =~ ^[0-9]{1,5}$ ]] && ((10#$port > 0 && 10#$port < 65536)) || die '端口必须为 1～65535'
port=$((10#$port))
[[ "$bind" == 127.0.0.1 || "$bind" == 0.0.0.0 ]] || die '--bind 仅支持 127.0.0.1 或 0.0.0.0'
[[ "$repository" =~ ^[a-z0-9][a-z0-9-]*/[a-z0-9][a-z0-9_-]*$ ]] || die '仓库应为小写 owner/repository'
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die '版本必须为稳定版本号，例如 0.2.4'
if [[ -z "$origin" ]]; then origin="http://localhost:$port"; fi
[[ "$origin" =~ ^https?://(\[[0-9A-Fa-f:]+\]|[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?)(:[0-9]{1,5})?/?$ ]] || die '访问地址必须是 HTTP/HTTPS 来源地址，不包含账号、路径、查询或片段'
origin=${origin%/}
if [[ -n "$build_proxy" ]]; then
  [[ "$build_proxy" =~ ^https?://(\[[0-9A-Fa-f:]+\]|[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?)(:[0-9]{1,5})?/?$ ]] || die '构建代理必须是无账号、路径或查询的 HTTP/HTTPS 来源地址'
fi
command -v docker >/dev/null || die '请先安装并启动 Docker 和 Compose 插件'
docker info >/dev/null 2>&1 || die 'Docker 未运行或当前用户没有访问权限'
docker compose version >/dev/null 2>&1 || die '未找到 Docker Compose 插件'

if [[ -e "$destination" || -L "$destination" ]]; then
  [[ -d "$destination" && ! -L "$destination" && -f "$destination/.infra-expiry-install" && ! -L "$destination/.infra-expiry-install" && -f "$destination/.env" && ! -L "$destination/.env" ]] || die '安装目录已经存在且不是本安装器创建的实例，请选择新的 --dir'
  name=$(sed -n 's/^name=//p' "$destination/.infra-expiry-install")
  mode=$(sed -n 's/^mode=//p' "$destination/.infra-expiry-install")
  [[ "$name" =~ ^[a-z0-9][a-z0-9_-]{0,62}$ && ( "$mode" == build || "$mode" == image ) ]] || die '安装标记损坏，请检查原配置'
  [[ "$mode" == build ]] && build=1 || build=0
  echo '检测到已有安装，保留原有 .env 与数据；本次配置参数不覆盖原值。'
else
  command -v openssl >/dev/null || die '未找到 openssl，无法生成随机初始密码'
  if docker volume inspect "${name}_data" >/dev/null 2>&1 || [[ -n "$(docker ps --all --filter "label=com.docker.compose.project=$name" --format '{{.ID}}')" ]]; then
    die '此实例名已有容器或数据卷，请用 --name 指定新实例，避免误用已有数据'
  fi
  stage=$(mktemp -d)
  cleanup() {
    code=$?
    trap - EXIT
    if [[ -n "$stage" ]]; then rm -rf -- "$stage" || code=1; fi
    exit "$code"
  }
  trap cleanup EXIT
  if ((build)); then
    source_root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)
    [[ -f "$source_root/Dockerfile" ]] || die '--build 必须运行源码仓库内的 scripts/install.sh'
    (
      cd "$source_root"
      tar --exclude='node_modules' --exclude='dist' --exclude='__pycache__' --exclude='*.log' \
        -cf - .dockerignore Dockerfile LICENSE third_party go.mod go.sum cmd internal migrations web compose.yaml compose.maintenance.yaml scripts/backup.sh scripts/install.sh
    ) | tar -xf - -C "$stage"
    mkdir -p "$stage/internal/webui/dist"
    touch "$stage/internal/webui/dist/.gitkeep"
    image="${name}:local"
    mode=build
  else
    command -v curl >/dev/null || die '未找到 curl'
    mkdir -p "$stage/scripts"
    base="https://raw.githubusercontent.com/$repository/v$version"
    curl --proto '=https' --tlsv1.2 -fsSL "$base/deploy/compose.yaml" -o "$stage/compose.yaml"
    curl --proto '=https' --tlsv1.2 -fsSL "$base/compose.maintenance.yaml" -o "$stage/compose.maintenance.yaml"
    curl --proto '=https' --tlsv1.2 -fsSL "$base/scripts/backup.sh" -o "$stage/scripts/backup.sh"
    image="ghcr.io/$repository:$version"
    mode=image
  fi
  secret=$(openssl rand -hex 24)
  cat > "$stage/.env" <<ENV
COMPOSE_PROJECT_NAME=$name
APP_IMAGE=$image
APP_VERSION=$version
APP_PORT=$port
APP_BIND_ADDRESS=$bind
PUBLIC_ORIGIN=$origin
OPERATOR_USERNAME=admin
OPERATOR_PASSWORD=$secret
BUSINESS_TIMEZONE=Asia/Shanghai
GOMEMLIMIT=96MiB
ENV
  unset secret
  printf 'name=%s\nmode=%s\n' "$name" "$mode" > "$stage/.infra-expiry-install"
  chmod 600 "$stage/.env" "$stage/.infra-expiry-install"
  mkdir -p "$(dirname "$destination")"
  # Reject a concurrent installer before publishing this instance directory.
  mkdir -m 700 "$destination" || die '安装目录创建失败，未覆盖已有目录'
  cp -R "$stage/." "$destination/"
fi
destination=$(cd "$destination" && pwd -P)
chmod 700 "$destination/scripts/backup.sh"
compose=(env -u APP_IMAGE -u APP_VERSION -u APP_PORT -u APP_BIND_ADDRESS
  -u PUBLIC_ORIGIN -u TRUSTED_PROXIES -u OPERATOR_USERNAME -u OPERATOR_PASSWORD -u BUSINESS_TIMEZONE
  -u JOBS_WORKERS -u JOBS_MAX_PENDING -u ALLOW_PRIVATE_NETWORKS -u DNS_PROXY_URL -u GOMEMLIMIT
  -u COMPOSE_PROJECT_NAME -u COMPOSE_ENV_FILES -u COMPOSE_DISABLE_ENV_FILE
  docker compose --env-file "$destination/.env" --project-directory "$destination" --project-name "$name" -f "$destination/compose.yaml")
if ((build)); then
  build_command=("${compose[@]}" build)
  if [[ -n "$build_proxy" ]]; then
    build_command+=(--build-arg "HTTPS_PROXY=$build_proxy" --build-arg "HTTP_PROXY=$build_proxy")
  fi
  "${build_command[@]}" app
else
  "${compose[@]}" pull app
fi
if ! "${compose[@]}" up -d --wait --wait-timeout 120 app; then
  echo "启动未通过健康检查。配置与数据已保留；请在安装目录执行 docker compose logs --tail 100 app 排查：$destination" >&2
  exit 1
fi
printf '部署已通过健康检查。安装目录：%s\n' "$destination"
echo '账号默认为 admin；初始密码在 .env 的 OPERATOR_PASSWORD 中，请私下查看。'
echo '访问地址以 .env 中 PUBLIC_ORIGIN 为准；首次登录后可在系统设置修改密码。'
