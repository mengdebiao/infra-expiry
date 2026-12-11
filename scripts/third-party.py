#!/usr/bin/env python3
"""Collect conservative dependency notices from installed, pinned dependencies."""
import json
import os
from pathlib import Path
import re
import subprocess

ROOT = Path(__file__).resolve().parents[1]


def main():
    destination = ROOT/'third_party'
    destination.mkdir(exist_ok=True)
    components = []

    def collect(ecosystem, name, version, directory, declared='see license text'):
        folder = destination/ecosystem/re.sub(r'[^a-zA-Z0-9_.-]', '_', name)
        sources = sorted(p for p in directory.iterdir() if p.is_file()
                         and p.name.upper().startswith(('LICENSE', 'LICENCE', 'COPYING', 'NOTICE', 'COPYRIGHT')))
        if not sources and name == 'lodash-unified':
            # The published wrapper has an MIT declaration but no standalone license file.
            # Preserve its original author/license metadata rather than inventing copyright text.
            sources = [directory/'package.json']
        if not sources:
            raise RuntimeError(f'No license text found: {name}@{version}')
        folder.mkdir(parents=True, exist_ok=True)
        files = []
        for source in sources:
            target = folder/source.name
            target.write_bytes(source.read_bytes())
            files.append(str(target.relative_to(ROOT)))
        components.append(dict(ecosystem=ecosystem, name=name, version=version,
                               declared_license=declared, files=files))

    modules = set()
    for architecture in ['amd64', 'arm64']:
        # Match the two published Docker targets, regardless of the maintainer's host.
        env = dict(os.environ, GOWORK='off', GOOS='linux', GOARCH=architecture, CGO_ENABLED='0')
        raw = subprocess.check_output(['go', 'list', '-deps', '-f', '{{if .Module}}{{.Module.Path}}|{{.Module.Version}}|{{.Module.Dir}}{{end}}', './cmd/server'], cwd=ROOT, env=env, text=True)
        modules.update(raw.splitlines())
    for line in sorted(modules):
        if not line:
            continue
        name, version, directory = line.split('|')
        if version:
            collect('go', name, version, Path(directory))
    goroot = Path(subprocess.check_output(['go', 'env', 'GOROOT'], text=True).strip())
    goversion = subprocess.check_output(['go', 'env', 'GOVERSION'], text=True).strip()
    collect('go', 'Go standard library', goversion, goroot, 'BSD-3-Clause')

    tree = json.loads(subprocess.check_output(['pnpm', 'list', '--prod', '--depth', 'Infinity', '--json'], cwd=ROOT/'web', text=True))
    packages = {}

    def visit(dependencies):
        for name, package in dependencies.items():
            directory = Path(package['path'])
            # Optional platform/build dependencies absent on this machine are not redistributed.
            if directory.is_dir():
                packages[(name, package['version'])] = directory
            visit(package.get('dependencies', {}))

    visit(tree[0]['dependencies'])
    for (name, version), directory in sorted(packages.items()):
        # Native rolldown build bindings are never shipped in the SPA or Go image.
        if name.startswith('@rolldown/binding-'):
            continue
        metadata = json.loads((directory/'package.json').read_text())
        collect('npm', name, version, directory, metadata.get('license', 'see license text'))
    components.sort(key=lambda x: (x['ecosystem'], x['name'], x['version']))
    (destination/'manifest.json').write_text(json.dumps({'scope': 'Go server dependencies for linux/amd64 and linux/arm64 with CGO disabled, and installed frontend production dependency tree; conservative superset of bundled code', 'components': components}, ensure_ascii=False, indent=2)+'\n')
    (destination/'README.md').write_text('''# 第三方许可声明

本目录保留 Go 服务及前端生产依赖树的许可和声明文本。清单是保守范围，包含某些只参与构建的传递依赖，不表示它们都在运行时执行。实际版本见 manifest.json，具体授权以各依赖的原始许可文本为准。

Go 清单覆盖发布镜像的 Linux amd64 与 arm64 依赖，使用与镜像相同的 CGO_ENABLED=0，不受维护者操作系统影响。

`lodash-unified` 的已发布包没有独立 LICENSE 文件，原 package.json 声明作者 Jack Works 与 MIT；这里保留原声明，不编造版权年份或替换授权。底层 lodash 与 lodash-es 的完整许可文本另行保留。

更新固定依赖并安装后，运行 `python3 scripts/third-party.py` 更新本目录。不要提交包管理器输出的本机路径。容器基础镜像的组件和声明由基础镜像保留；业务思路参考项目不作为随程序分发的依赖。
''')
    print(f'Collected notices for {len(components)} components; no machine paths in manifest.')


if __name__ == '__main__':
    main()
