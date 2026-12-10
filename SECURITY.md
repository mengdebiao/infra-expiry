# 安全报告

请使用 GitHub 仓库的 **Security → Report a vulnerability** 提交私密报告：

https://github.com/mengdebiao/infra-expiry/security/advisories/new

仓库已开启 Private vulnerability reporting。请勿在公开 Issue 中附上真实凭据或可利用细节。

报告应包含受影响版本、可复现步骤、影响和修复建议。使用合成资产和测试密钥，去掉域名清单、IP、Cookie、密码、BarkKey、数据库及备份。

安全修复优先提供于最新稳定版本，目前没有旧版本的长期支持承诺。使用旧版前检查 Release 说明，并保留完整备份以便升级。

默认一个部署实例一个登录身份，无开放注册。公网部署使用HTTPS，保持PUBLIC_ORIGIN与实际访问地址一致。完整备份包含通知加密密钥，应保存在私有存储。项目不会要求提供真实备份或设备Key来排查公开Issue。
