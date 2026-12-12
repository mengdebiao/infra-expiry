# InfraExpiry · 到期台账

集中管理域名、SSL 证书和服务器的到期时间、续费记录与服务商入口，通过 Bark 接收到期提醒。

一个容器即可运行，内置 SQLite，无需另装数据库。每个部署实例只有一个登录账号，支持明亮、暗黑与自动主题。

[功能](#功能范围) · [截图](#界面预览) · [部署](#快速开始) · [1Panel](#1panel)

## 功能范围

- **资产管理**：域名、SSL 证书、服务器及分组，支持搜索、筛选与批量操作。
- **到期检测**：域名 RDAP、SSL 有效期检测，支持手动核对日期。
- **续费记录**：登记付款、补录历史、打开服务商平台；支持不再续费和归档。
- **服务器配置**：记录服务商、IP、地区、CPU、内存、磁盘及续费价格。
- **提醒与状态**：Bark 通知、系统日志及任务运行状态。
- **数据保护**：数据库自动迁移、完整备份与恢复。

## 界面预览

![到期台账概览 · 明亮模式](docs/images/dashboard-light.jpg)

![域名管理](docs/images/domains-light.jpg)

![SSL 证书 · 暗黑模式](docs/images/ssl-dark.jpg)

![服务器台账 · 暗黑模式](docs/images/servers-dark.jpg)

![服务器配置](docs/images/server-configuration-light.jpg)

![续费登记](docs/images/renewal-light.jpg)

![系统状态 · 暗黑模式](docs/images/system-status-dark.jpg)

截图均为演示数据。

## 快速开始

准备好 Docker 和 Docker Compose，执行：

```sh
curl -fL https://raw.githubusercontent.com/mengdebiao/infra-expiry/v0.2.6/scripts/install.sh -o /tmp/infra-expiry-install.sh && \
  bash /tmp/infra-expiry-install.sh --version 0.2.6
```

安装器自动生成密码、拉取镜像并等待启动完成，支持 Linux amd64 / arm64。版本下载见 [GitHub Release](https://github.com/mengdebiao/infra-expiry/releases)。

- **访问**：本机打开 `http://localhost:8081`。
- **登录**：账号 `admin`，密码在 `$HOME/infra-expiry/.env` 的 `OPERATOR_PASSWORD` 中。
- **服务器部署**：安装命令追加 `--origin https://expiry.example.com`，替换为自己的域名，并配置 HTTPS 反向代理至 `http://127.0.0.1:8081`。

直接使用 Docker 命令

在私有部署目录创建 `.env`，填入12～128字节随机密码，并执行 `chmod 600 .env`：

```dotenv
OPERATOR_USERNAME=admin
OPERATOR_PASSWORD=
PUBLIC_ORIGIN=http://localhost:8081
```

```sh
docker run -d --name infra-expiry \
  --restart unless-stopped --stop-timeout 50 \
  --read-only --cap-drop ALL --security-opt no-new-privileges:true \
  -p 127.0.0.1:8081:8081 --env-file .env \
  -e ADDRESS=:8081 -e DATA_DIR=/data -e GOMEMLIMIT=96MiB \
  --mount type=volume,source=infra-expiry_data,target=/data \
  ghcr.io/mengdebiao/infra-expiry:0.2.6
```

访问与登录方式同上。数据保存在 `infra-expiry_data` 命名卷，升级时保留该卷。独立 Docker 容器的备份与升级见[备份文档](docs/backup-restore.md#独立-docker-容器)。

## 1Panel

在“容器 → 编排”中粘贴下方模板，填写密码和访问域名后部署。宿主机端口为 **18090**，数据保存到 `/opt/projects/infra-expiry/data`。

### 容器编排

先在服务器终端创建数据目录并设置写入权限：

```sh
sudo install -d -o 65532 -g 65532 -m 700 /opt/projects/infra-expiry/data
```

```yaml
# 1Panel：容器 → 编排 → 创建，填写独立编排名称后粘贴本文件。
# 按 README 准备宿主机数据目录，填写初始密码和实际访问地址，再启动。
# 升级时保留数据目录与挂载，只修改镜像版本。
services:
  app:
    image: ghcr.io/mengdebiao/infra-expiry:0.2.6
    ports:
      - '127.0.0.1:18090:8081' # 左侧 18090 可改为未占用的宿主机端口
    environment:
      ADDRESS: ':8081'
      DATA_DIR: /data
      OPERATOR_USERNAME: 'admin'
      OPERATOR_PASSWORD: '' # 必填：12～128 字节随机密码；$ 写成 $$，单引号写成两个单引号
      PUBLIC_ORIGIN: 'https://expiry.example.com' # 改为浏览器实际访问地址，不带路径
      TRUSTED_PROXIES: '' # 受控反代可填 '*'，须按 1Panel 指南覆盖转发头；默认忽略转发头
      BUSINESS_TIMEZONE: 'Asia/Shanghai'
      GOMEMLIMIT: '96MiB' # Go 运行时内存软目标，实际占用可超出，通常保持默认
    volumes:
      - '/opt/projects/infra-expiry/data:/data' # 宿主机目录:容器目录；先准备目录及65532写入权限
    networks:
      - 1panel-network
    read_only: true
    cap_drop:
      - ALL
    security_opt:
      - no-new-privileges:true
    restart: unless-stopped
    stop_grace_period: 50s
    healthcheck:
      test: ['CMD', '/server', 'health']
      interval: 10s
      timeout: 5s
      start_period: 20s
      retries: 3
networks:
  # 1Panel 默认会创建此网络。若你的服务器网络名不同，在 1Panel -> 容器 -> 网络中查看后修改。
  1panel-network:
    external: true
```

在“容器 → 网络”确认 `1panel-network` 存在；名称不同则修改模板中两处网络名称。独立 YAML 见[编排文件](deploy/1panel/compose.yaml)。

部署后配置 HTTPS 反向代理。同宿主网络可代理到 `http://127.0.0.1:18090`；独立代理容器通过共享网络访问应用容器的8081端口。

记录客户端 IP 时，受控反代部署可设置 `TRUSTED_PROXIES: '*'`，并按[1Panel 指南](docs/1panel.md#客户端-ip)覆盖转发头。升级时修改原编排的镜像版本，保留数据目录与挂载。

## 资产与续费

到期时间支持时分秒，按系统时区填写和显示；手工选择日期默认 `23:59:59`，可修改。

- **登记续费**：记录付款并更新期限；补录或编辑历史不改变当前期限。
- **不再续费**：立即停止提醒，到期后自动归档。
- **立即归档**：现在停止提醒与检测，保留资产资料和续费历史。

资产详情提供上述操作及恢复管理入口。本系统不会替你关闭服务商平台的自动续费。

## 提醒与检测

在“系统设置”配置 Bark 服务地址和设备 Key，发送测试通知后开启提醒。Key 加密保存；提醒归入“到期台账”分组，按业务时区每日发送，发送记录可在系统日志查看。

容器日志显示启动配置、数据库检查与逐项迁移、升级前快照、后台任务和停止过程；时间按 `BUSINESS_TIMEZONE` 显示到毫秒，失败时标明阶段。业务操作与检测记录在网页“系统日志”查看。

外部检测失败时保留已知日期；排查原因查看资产检测结果与系统日志。“系统状态”显示调度、执行器及通知渠道状态。

## 配置

主要配置在 `.env`，1Panel 则在编排的 `environment` 中修改：

| 参数                | 用途                                                     |
| ------------------- | -------------------------------------------------------- |
| `PUBLIC_ORIGIN`     | 浏览器实际访问地址，不带路径；改域名后同步修改并重新部署 |
| `OPERATOR_PASSWORD` | 仅初始化账号；已有密码在系统设置修改                     |
| `TRUSTED_PROXIES`   | 代理 IP / CIDR；`*` 信任所有来源并读取转发链第一项，仅用于受控反代入口 |
| `BUSINESS_TIMEZONE` | 提醒、付款日期与容器日志的时区，默认 `Asia/Shanghai`       |

## 备份与升级

安装器或 Compose 部署，在安装目录执行：

```sh
./scripts/backup.sh --keep 14
```

完整备份包含数据库和通知密钥，默认保存到 `$HOME/.local/state/infra-expiry/backups`。备份会短暂停止应用，完成后恢复运行；应另存一份到独立存储。

升级前先备份，将 `.env` 的 `APP_IMAGE` 改为已发布的目标版本，再执行：

```sh
docker compose pull app
docker compose up -d --wait --wait-timeout 120 app
```

保留实例名与数据卷，不使用 `docker compose down -v`。完整恢复、回退和密码重置见[备份文档](docs/backup-restore.md)；版本变更见[CHANGELOG](CHANGELOG.md)。

## 常见问题

- **启动报 permission denied**：数据目录需要允许容器UID 65532写入，按[1Panel权限说明](docs/1panel.md#容器编排)处理。
- **修改初始密码后仍不能登录**：该参数只用于首次初始化，已有账号在系统设置修改；忘记密码见[密码重置](docs/backup-restore.md#密码重置)。
- **更换域名后登录异常**：更新`PUBLIC_ORIGIN`并重新部署，确保与浏览器实际访问地址一致。

## 开发与贡献

后端：Go、chi、Huma、goose、SQLite。前端：Vue、Element Plus。依赖版本见 `go.mod` 与 `web/package.json`。

开发检查命令

```sh
cd web
pnpm install --frozen-lockfile
pnpm test
pnpm typecheck
pnpm build
cd ..
cp -R web/dist/. internal/webui/dist/
go test -race ./...
go vet ./...
python3 -m unittest discover -s scripts/tests
```

欢迎提交 Issue 和 Pull Request。请阅读[贡献指南](CONTRIBUTING.md)；架构、诊断与发布规则见[开发与维护](docs/maintaining.md)，安全问题见[安全报告](SECURITY.md)。

## 致谢与许可证

资产台账思路参考 mouday/domain-admin、domain-admin-web 和 DomainMOD。项目采用 [MIT](LICENSE)，第三方依赖保留各自的许可证与版权声明，详见 `third_party/`。
