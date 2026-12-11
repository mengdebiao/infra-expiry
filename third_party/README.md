# 第三方许可声明

本目录保留 Go 服务及前端生产依赖树的许可和声明文本。清单是保守范围，包含某些只参与构建的传递依赖，不表示它们都在运行时执行。实际版本见 manifest.json，具体授权以各依赖的原始许可文本为准。

Go 清单覆盖发布镜像的 Linux amd64 与 arm64 依赖，使用与镜像相同的 CGO_ENABLED=0，不受维护者操作系统影响。

`lodash-unified` 的已发布包没有独立 LICENSE 文件，原 package.json 声明作者 Jack Works 与 MIT；这里保留原声明，不编造版权年份或替换授权。底层 lodash 与 lodash-es 的完整许可文本另行保留。

更新固定依赖并安装后，运行 `python3 scripts/third-party.py` 更新本目录。不要提交包管理器输出的本机路径。容器基础镜像的组件和声明由基础镜像保留；业务思路参考项目不作为随程序分发的依赖。
