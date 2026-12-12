# InfraExpiry 0.2.6

完善受控反代下的客户端 IP 获取与 1Panel 配置说明。

- 新增 `TRUSTED_PROXIES=*`，直接读取转发链第一项，无需填写具体代理或 Docker 网关 IP。
- 默认空配置仍忽略转发头；指定代理 IP / CIDR 的规则保持不变。
- 补充 IPv6、非法转发头及登录、资产操作、系统日志的集成测试。

## 升级

先做完整备份，将原编排的镜像改为 `ghcr.io/mengdebiao/infra-expiry:0.2.6`，拉取并重新部署，保留数据挂载。本版本没有数据库变更。

在 1Panel 使用本机受控反代时，先在网站反代 `location` 中覆盖这两行并重载：

```nginx
proxy_set_header X-Real-IP $remote_addr;
proxy_set_header X-Forwarded-For $remote_addr;
```

代理配置生效后，在新版本编排中设置 `TRUSTED_PROXIES: '*'` 并重新部署。不要使用 `$proxy_add_x_forwarded_for`；保留宿主端口的 `127.0.0.1` 绑定并限制共享网络访问，避免绕过代理伪造 IP。若前面还有 CDN 或其他代理，先在入口正确配置其真实 IP 处理。旧镜像不支持 `'*'`，请使用本版本后再启用。

重新登录或新增一次操作，核对系统日志中的 IP；已有日志不会改变。详见 [1Panel 指南](https://github.com/mengdebiao/infra-expiry/blob/v0.2.6/docs/1panel.md#客户端-ip)。
