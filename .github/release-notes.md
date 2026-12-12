# InfraExpiry 0.2.7

简化系统日志的请求 IP 获取。

- 优先取 `X-Forwarded-For` 第一项，没有该头时取连接地址，并去掉 `::ffff:` 前缀。
- 不再依赖代理 IP 配置或逐跳判断，移除 `TRUSTED_PROXIES`。
- 补充 IPv4、IPv6、多值转发头、连接地址回退及操作日志集成测试。

## 升级

先做完整备份并保留原数据挂载。本版本没有数据库变更，旧编排中的 `TRUSTED_PROXIES` 可删除。

先在网站反代 `location` 中覆盖以下两行并重载，避免客户端伪造转发链第一项：

```nginx
proxy_set_header X-Real-IP $remote_addr;
proxy_set_header X-Forwarded-For $remote_addr;
```

确认代理配置生效后，将镜像更新为 `ghcr.io/mengdebiao/infra-expiry:0.2.7`，拉取并重新部署。保留宿主端口的 `127.0.0.1` 绑定并限制共享网络访问。若前面还有 CDN 或其他代理，先配置入口代理的真实 IP 处理。应用只读取收到的地址，不会查询客户端公网 IP；已有日志不会改变。

部署后重新登录或新增操作，核对新日志中的 IP。详见 [1Panel 指南](https://github.com/mengdebiao/infra-expiry/blob/v0.2.7/docs/1panel.md#客户端-ip)。
