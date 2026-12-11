#!/usr/bin/env python3
"""Build allowlisted deployment artifacts; never archive the working directory wholesale."""
import argparse
import gzip
import hashlib
import io
import json
from pathlib import Path
import re
import tarfile

ROOT = Path(__file__).resolve().parents[1]
SOURCE_VERSION = json.loads((ROOT/'web/package.json').read_text())['version']


def archive(path, members):
    with path.open('wb') as out, gzip.GzipFile(filename='', mode='wb', fileobj=out, mtime=0) as compressed:
        with tarfile.open(fileobj=compressed, mode='w') as tar:
            for name, (data, mode) in sorted(members.items()):
                info = tarfile.TarInfo(name)
                info.size = len(data)
                info.mode = mode
                info.mtime = 0
                tar.addfile(info, io.BytesIO(data))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--version', default=SOURCE_VERSION)
    parser.add_argument('--repository', default='mengdebiao/infra-expiry')
    parser.add_argument('--output', type=Path, default=ROOT/'release')
    args = parser.parse_args()
    if not re.fullmatch(r'[0-9]+\.[0-9]+\.[0-9]+', args.version):
        parser.error('expected stable semver, e.g. 0.1.0')
    if not re.fullmatch(r'[a-z0-9][a-z0-9-]*/[a-z0-9][a-z0-9_-]*', args.repository):
        parser.error('expected lowercase owner/repository')
    args.output.mkdir(parents=True, exist_ok=True)

    def source(path):
        return (ROOT/path).read_text().replace('mengdebiao/infra-expiry', args.repository).replace(SOURCE_VERSION, args.version).encode()

    panel_compose = source('deploy/1panel/compose.yaml')
    deploy = {'infra-expiry/compose.yaml': (source('deploy/compose.yaml'), 0o644),
              'infra-expiry/1panel-compose.yaml': (panel_compose, 0o644),
              'infra-expiry/compose.maintenance.yaml': (source('compose.maintenance.yaml'), 0o644),
              'infra-expiry/scripts/backup.sh': (source('scripts/backup.sh'), 0o755),
              'infra-expiry/LICENSE': (source('LICENSE'), 0o644),
              'infra-expiry/docs/backup-restore.md': (source('docs/backup-restore.md'), 0o644),
              'infra-expiry/.env.example': (f'''# Required: choose a unique name for this deployment instance
COMPOSE_PROJECT_NAME=
OPERATOR_USERNAME=admin
OPERATOR_PASSWORD=
APP_IMAGE=ghcr.io/{args.repository}:{args.version}
APP_VERSION={args.version}
APP_PORT=8081
APP_BIND_ADDRESS=127.0.0.1
PUBLIC_ORIGIN=http://localhost:8081
BUSINESS_TIMEZONE=Asia/Shanghai
GOMEMLIMIT=96MiB
'''.encode(), 0o600),
              'infra-expiry/README.md': (f'''# InfraExpiry 镜像部署包

复制 .env.example 为 .env，填写唯一COMPOSE_PROJECT_NAME、至少12字节随机初始密码及实际访问地址，执行 docker compose up -d --wait。镜像必须已经发布。

安装、配置、使用与升级统一见[项目README](https://github.com/{args.repository}/blob/v{args.version}/README.md)。本包只提供镜像部署，源码构建命令需完整源码仓库。

完整备份、恢复与密码维护见[本地备份文档](docs/backup-restore.md)。

1Panel 用户先在服务器执行 `sudo install -d -o 65532 -g 65532 -m 700 /opt/projects/infra-expiry/data`，再将 [1panel-compose.yaml](1panel-compose.yaml) 粘贴到“容器 → 编排”，直接填写初始密码和实际访问地址，无需另建 .env。数据绑定到该宿主机目录；多个实例使用不同目录与端口。升级前备份，保持原编排名称和数据挂载，修改镜像版本后重新部署。
'''.encode(), 0o644)}
    target = args.output/f'infra-expiry-deploy-{args.version}.tar.gz'
    archive(target, deploy)
    files = [target]
    installer = args.output/'install.sh'
    installer.write_bytes(source('scripts/install.sh'))
    installer.chmod(0o755)
    files.append(installer)
    compose_attachment = args.output/f'infra-expiry-1panel-compose-{args.version}.yaml'
    compose_attachment.write_bytes(panel_compose)
    files.append(compose_attachment)
    (args.output/'SHA256SUMS').write_text(''.join(hashlib.sha256(p.read_bytes()).hexdigest()+'  '+p.name+'\n' for p in files))
    print(f'Created {len(files)} release artifacts and SHA256SUMS in {args.output}')


if __name__ == '__main__':
    main()
