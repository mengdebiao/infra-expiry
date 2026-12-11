# 完整备份与恢复

完整备份保存 `app.sqlite` 的一致性快照、`notification.key` 和 `manifest.json`。归档包含操作员账号、会话、资产、域名与服务器续费、幂等请求记录、设置、任务和日志。清单记录格式版本、应用版本、迁移版本、文件 SHA-256 和资产数量，验证时还检查数据库完整性、外键、迁移摘要，以及通知密钥能否解密数据库中的 Bark 配置。

清单按归档实际迁移版本验证，恢复后在启动时执行待运行的迁移。二进制拒绝读取更高版本数据库或摘要不一致的迁移；无法安全降级时，用升级前完整备份恢复到独立空目录。

归档中的通知加密密钥为原始字节，整个备份应当视为敏感数据：目录 0700、归档 0600，不上传公开仓库。SHA-256 用于发现损坏，不提供来源签名或归档加密。需要异地保管时，用自己的加密存储或加密备份工具保存归档。

## 日常备份

在项目目录执行，脚本也支持从其他工作目录调用：

```sh
./scripts/backup.sh
# 指定私有目录和保留数
./scripts/backup.sh --dir "$HOME/.local/state/infra-expiry/backups" --keep 14
```

默认目录为 `$HOME/.local/state/infra-expiry/backups`。目录必须在应用数据目录之外；不能是其父目录、子目录或这些路径的符号链接别名。macOS 大小写别名和同一目录的重复挂载也会被识别。自定义 Docker 绑定挂载时，必须在宿主机确保备份目录不属于数据目录；容器不能总是识别子目录被重新挂载后的祖先关系。应用仍在运行时，裸维护命令会因目录锁而拒绝；脚本会短暂停止应用，生成并重新验证完整备份，然后恢复原来的运行状态并等待健康检查。原本停止的应用保持停止。

备份成功后才按实例保留最近 14 份完整备份；`--keep 0` 保留全部。本次新归档始终保留，系统时间回拨也不会将其立即删除。不会删除其他实例、未知名称、符号链接或未通过校验的文件。损坏但名称符合规则的旧备份会留下并在 JSON 的 `warnings` 中报告。应用升级前的内部 SQLite 快照仍保存在数据卷 `backups/`，不受完整备份保留策略影响，也不能代替完整备份。

脚本 stdout 为 JSON，其中 `archive` 是维护容器内 `/backup/` 的路径；同名文件位于指定的宿主机备份目录。成功归档的文件名是 `backup-<实例标识>-<UTC时间>.tar.gz`。

Linux 主机上，应用以 UID/GID 65532 运行，绑定目录也必须允许该用户访问。可由 root 准备目录并执行脚本：

```sh
sudo install -d -o 65532 -g 65532 -m 700 /srv/infra-expiry/backups
sudo ./scripts/backup.sh --dir /srv/infra-expiry/backups --keep 14
```

不要将目录改为 777。macOS Docker Desktop 使用共享文件目录，权限映射与 Linux 不同。始终检查备份成功和校验结果。

需要每日执行时，可以在 Linux root 的 crontab 中添加以下示例，替换项目路径；此项目不会自行安装定时任务：

```cron
0 3 * * * /srv/infra-expiry/scripts/backup.sh --dir /srv/infra-expiry/backups --keep 14 >> /var/log/infra-expiry-backup.log 2>&1
```

应检查备份任务退出状态并将备份复制到独立存储。只放在同一磁盘不能防止主机或磁盘故障。

## 独立 Docker 容器

直接使用 `docker run`，或由1Panel创建的容器，可以通过容器名定位实际镜像与 `/data` 数据挂载。下面的 Linux 示例支持 Docker 命名卷和宿主机绑定目录；先确认容器名属于本实例。备份目录必须在数据目录之外，不能是其父目录或子目录：

```sh
sudo install -d -o 65532 -g 65532 -m 700 /srv/infra-expiry-backups

# 替换为本实例的真实容器名
app_container=infra-expiry
backup_dir=/srv/infra-expiry-backups
data_mount=$(docker inspect --format '{{range .Mounts}}{{if eq .Destination "/data"}}{{if eq .Type "volume"}}type=volume,source={{.Name}},target=/data{{else if eq .Type "bind"}}type=bind,source={{.Source}},target=/data{{end}}{{end}}{{end}}' "$app_container")
image_id=$(docker inspect --format '{{.Image}}' "$app_container")
test -n "$data_mount" || { echo '没有找到本实例的数据卷或绑定目录'; exit 1; }
was_running=$(docker inspect --format '{{.State.Running}}' "$app_container")

# 退出时恢复原本运行的容器，备份失败也会执行
(
  if [ "$was_running" = true ]; then
    restore_running() {
      operation_status=$?
      trap - EXIT
      if ! docker start "$app_container" >/dev/null; then
        echo '恢复应用运行失败，请检查容器并手动启动' >&2
        exit 1
      fi
      exit "$operation_status"
    }
    trap restore_running EXIT
    docker stop --timeout 50 "$app_container" || exit 1
  fi
  docker run --rm --network none --read-only --cap-drop ALL \
    --security-opt no-new-privileges:true \
    --mount "$data_mount" \
    --mount "type=bind,source=$backup_dir,target=/backup" \
    -e DATA_DIR=/data -e TMPDIR=/backup "$image_id" \
    backup --output-dir /backup --keep 14
) || { echo '备份失败，请检查错误并确认容器恢复运行' >&2; exit 1; }

if [ "$was_running" = true ]; then
  attempt=0
  until docker exec "$app_container" /server health >/dev/null 2>&1; do
    attempt=$((attempt + 1))
    if [ "$attempt" -ge 30 ]; then
      echo '应用未在30秒内恢复健康，请检查容器日志' >&2
      exit 1
    fi
    sleep 1
  done
fi
```

macOS Docker Desktop按共享目录实际权限准备私有备份目录。上面的维护容器使用原实例的确切镜像、禁用网络，只挂载目标数据卷或绑定目录与备份目录；不向其他实例操作。应用原本停止时保持停止，最后的健康检查只用于原本运行的实例。保存归档到独立私有存储，`.env`与代理配置另行保管。

独立容器升级时先备份，拉取新版本，停止并移除原容器，再用README启动命令和原数据挂载重建。`docker rm`只移除容器，不使用删除卷参数；保留数据卷或绑定目录和升级前完整归档。1Panel 在原编排中修改镜像并重新部署，保留数据挂载。回退使用下方恢复流程，不能让旧镜像直接读取已经升级的数据库。

## 校验备份

Compose实例从项目目录执行，设置已有私有备份目录，再使用归档文件名：

```sh
export BACKUP_DIR="$HOME/.local/state/infra-expiry/backups"
docker compose -f compose.yaml -f compose.maintenance.yaml run --rm --no-deps app \
  verify-backup --archive /backup/backup-实例标识-时间.tar.gz
```

独立Docker或1Panel容器可使用上面定位的 `image_id` 与宿主机 `backup_dir`，不挂载原数据目录：

```sh
docker run --rm --network none --read-only --cap-drop ALL \
  --security-opt no-new-privileges:true \
  --mount "type=bind,source=$backup_dir,target=/backup" \
  -e TMPDIR=/backup "$image_id" \
  verify-backup --archive /backup/backup-实例标识-时间.tar.gz
```

校验不需要停止应用，不修改原数据库，不发送通知。维护覆盖文件禁用网络；临时验证文件放在私有 `/backup` 绑定目录并在退出时删除，避免较大的数据库占用内存文件系统。归档只允许三个普通文件，数据库解压大小上限为 2 GiB，清单上限为 64 KiB；超过限制会报错。

## 恢复到独立目录

恢复只接受空 `DATA_DIR`，没有覆盖选项。用原实例的归档恢复时，应使用相同版本或更新的镜像；二进制拒绝比自身更高的 schema 和被修改过的历史迁移。恢复时不自动迁移，下一次应用启动按既有规则执行待运行迁移。

以下示例将数据恢复到宿主机的独立目录，不更改原数据卷：

```sh
export BACKUP_DIR="$HOME/.local/state/infra-expiry/backups"
export RESTORE_DIR="$HOME/.local/state/infra-expiry/restore-check"
# 填写与备份匹配的实际镜像；源码部署可用 infra-expiry:local
export RESTORE_IMAGE=ghcr.io/mengdebiao/infra-expiry:0.2.3
mkdir -m 700 "$RESTORE_DIR"
# Linux 改用 sudo install -d -o 65532 -g 65532 -m 700 "$RESTORE_DIR"
docker run --rm --network none --read-only --cap-drop ALL \
  --security-opt no-new-privileges:true \
  --mount "type=bind,source=$BACKUP_DIR,target=/backup,readonly" \
  --mount "type=bind,source=$RESTORE_DIR,target=/data" \
  -e DATA_DIR=/data "$RESTORE_IMAGE" \
  restore --archive /backup/backup-实例标识-时间.tar.gz

docker run --rm --network none --read-only --cap-drop ALL \
  --mount "type=bind,source=$RESTORE_DIR,target=/data" \
  -e DATA_DIR=/data "$RESTORE_IMAGE" status
```

恢复结果的清单应与备份清单一致，账号密码仍然是备份时的密码。文件摘要、数据库、迁移历史、资产数量和通知配置验证成功后才发布两个数据文件。发布完成前的普通失败会清理此次创建的数据文件；完成发布后的标记清理或同步失败会保留完整数据文件并报告错误；目录锁文件可能保留，可以再次恢复。

若恢复在发布期间被断电或强制终止，目标可能留下 `.restore-in-progress`。应用检测到标记后拒绝启动，避免生成错误的新密钥。保留该目录用于排查，重新创建另一个空目录恢复，不能简单删除标记后启动。未发布阶段中断可能留下 `.restore-*` 暂存目录，也建议换一个空目录重试。

验收恢复后的完整应用时，可先用 `--network none` 启动独立容器，通过 `docker exec <容器> /server health` 验证启动。正式切换到恢复目录前，停止原实例、保留原卷、绑定新目录并核对登录和资产。恢复包含待处理任务与有效会话，联网启动后后台任务按正常规则继续执行。

`.env`、访问域名、反向代理和 HTTPS 证书等部署配置不在数据归档中，应单独安全保管。忘记密码可按下方“密码重置”操作；重置会撤销旧会话。

## 磁盘诊断与失败处理

```sh
# 可在应用运行时使用；不打开 SQLite，也不会初始化空数据库
# 返回 total_bytes、available_bytes 与被检测路径
docker compose run --rm --no-deps app storage
```

生成备份需要快照、归档和校验暂存空间，提前检查至少约三倍数据库主文件大小加 16 MiB，实际写入不足时也会返回失败且保留旧备份。恢复按归档的数据库大小检查目标磁盘。不要为腾空间删除原数据卷或通知密钥；先处理可重建缓存或迁移备份存储。

脚本使用项目内 `.backup-script.lock/` 阻止同时运行。SIGINT/SIGTERM 和普通错误会触发恢复运行；SIGKILL、系统崩溃无法执行退出处理。遇到遗留锁时，先确认没有备份进程运行，检查应用是否健康，再移除锁目录。脚本报告“恢复应用运行失败”时，手动执行 `docker compose start app` 并检查 `docker compose logs app`。

## 密码重置

已经登录时，优先在系统设置修改密码。忘记密码需要在部署主机离线操作，不通过公开接口重置。下面是 Linux 示例，私有密码目录与应用数据目录分开：

```sh
sudo install -d -o 65532 -g 65532 -m 700 /srv/infra-expiry-private
sudo sh -c 'umask 077; openssl rand -hex 24 > /srv/infra-expiry-private/new-password; chown 65532:65532 /srv/infra-expiry-private/new-password'

# Compose实例在自己的目录执行，先停止应用
# 如果命令失败，检查错误后仍需恢复应用运行
docker compose stop app
docker compose run --rm --no-deps \
  --volume /srv/infra-expiry-private/new-password:/run/new-password:ro \
  app reset-password --password-file /run/new-password
docker compose start --wait --wait-timeout 45 app
```

独立Docker或1Panel实例准备同一份私有密码文件后，按自己的容器名定位镜像与数据挂载，支持命名卷与绑定目录。维护命令不联网；退出处理恢复原本运行的实例：

```sh
app_container=infra-expiry
data_mount=$(docker inspect --format '{{range .Mounts}}{{if eq .Destination "/data"}}{{if eq .Type "volume"}}type=volume,source={{.Name}},target=/data{{else if eq .Type "bind"}}type=bind,source={{.Source}},target=/data{{end}}{{end}}{{end}}' "$app_container")
image_id=$(docker inspect --format '{{.Image}}' "$app_container")
test -n "$data_mount" || { echo '没有找到本实例的数据卷或绑定目录'; exit 1; }
was_running=$(docker inspect --format '{{.State.Running}}' "$app_container")
(
  if [ "$was_running" = true ]; then
    restore_running() {
      operation_status=$?
      trap - EXIT
      if ! docker start "$app_container" >/dev/null; then
        echo '恢复应用运行失败，请检查容器并手动启动' >&2
        exit 1
      fi
      exit "$operation_status"
    }
    trap restore_running EXIT
    docker stop --timeout 50 "$app_container" || exit 1
  fi
  docker run --rm --network none --read-only --cap-drop ALL \
    --security-opt no-new-privileges:true \
    --mount "$data_mount" \
    --mount type=bind,source=/srv/infra-expiry-private/new-password,target=/run/new-password,readonly \
    -e DATA_DIR=/data "$image_id" \
    reset-password --password-file /run/new-password
) || { echo '密码重置失败，请检查错误并确认容器恢复运行' >&2; exit 1; }
```

原本运行的实例完成后，使用上方“独立 Docker 容器”章节的30秒健康等待确认恢复；原本停止的实例保持停止。重新登录时使用私有文件中的新密码。

新密码写入私有文件，不进入命令参数或日志；需由你私下读取并保存到密码管理器。完成后移除这份临时密码文件。macOS Docker Desktop 按共享目录的实际权限处理。文件必须是普通文件且权限0600或0400；应用不会因修改 `.env` 就重置已有密码。
