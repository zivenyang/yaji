#!/usr/bin/env python3
"""Verify and package the approved YAJI design assets. No network or dependencies."""
import argparse
from datetime import date
from hashlib import sha256
from io import BytesIO
import json
from pathlib import Path, PurePosixPath
import re
import subprocess
import sys
from zipfile import ZIP_DEFLATED, ZipFile, ZipInfo

ROOT = Path(__file__).resolve().parents[1]
MANIFEST = 'docs/brand/manifest.json'
CHECKSUMS = 'docs/brand/SHA256SUMS'
EXPORTER = 'scripts/brand-exports.py'


def release_inputs():
    manifest_bytes = (ROOT / MANIFEST).read_bytes()
    manifest = json.loads(manifest_bytes)
    version = manifest['version']
    if not re.fullmatch(r'\d+\.\d+\.\d+', version, re.ASCII):
        raise ValueError('manifest version must be MAJOR.MINOR.PATCH')
    released_on = date.fromisoformat(manifest['releasedOn'])
    if released_on.year < 1980 or released_on.year > 2107:
        raise ValueError('manifest release date is outside the ZIP date range')

    payload = {MANIFEST: manifest_bytes}
    for group in manifest['assets'].values():
        for name in group:
            rel = PurePosixPath(name)
            allowed = rel.parts[:2] == ('docs', 'brand') or rel.parts[:3] == ('web', 'public', 'brand')
            allowed |= name in {EXPORTER, 'scripts/brand-package.py', 'web/public/licenses/source-han-serif-OFL.txt'}
            if not allowed or '..' in rel.parts or rel.as_posix() != name or name in payload or name == CHECKSUMS:
                raise ValueError(f'unexpected or duplicate asset: {name}')
            src = ROOT / name
            if not src.resolve().is_relative_to(ROOT) or '\\' in name or '\n' in name:
                raise ValueError(f'invalid asset path: {name}')
            payload[name] = src.read_bytes()
    return version, released_on, payload


def write_archive(version, released_on, payload):
    intro = f'''# 雅集「聚八仙」品牌定版 v{version}

- [品牌规范与资产索引](docs/brand/README.md)
- [UI 设计基础](docs/brand/ui-foundation.md)
- [品牌图版](docs/brand/identity.png)
- [口号海报](docs/brand/examples/ai-gathering.html) · [一席新作](docs/brand/examples/open-studio.html)

保留此目录结构即可离线浏览。正式矢量与品牌色在 `web/public/brand/`。
如需检查文件完整性，在本目录运行 `python3 scripts/brand-package.py --check`。
'''
    stamp = (released_on.year, released_on.month, released_on.day, 0, 0, 0)
    bundle = BytesIO()
    with ZipFile(bundle, 'w') as archive:
        for name, data in sorted({'README.md': intro.encode('utf-8'), **payload}.items()):
            entry = ZipInfo(name, stamp)
            entry.create_system = 3
            entry.external_attr = 0o100644 << 16
            archive.writestr(entry, data, compress_type=ZIP_DEFLATED, compresslevel=9)

    output = ROOT / 'dist' / f'yaji-brand-v{version}.zip'
    data = bundle.getvalue()
    if output.exists():
        if output.read_bytes() != data:
            raise ValueError(f'refusing to overwrite a different archive: {output}')
    else:
        output.parent.mkdir(parents=True, exist_ok=True)
        with output.open('xb') as file:
            file.write(data)
    print(output)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    actions = parser.add_mutually_exclusive_group()
    actions.add_argument('--check', action='store_true', help='verify inputs without writing an archive')
    actions.add_argument('--write-checksums', action='store_true', help='record checksums after approving a new version')
    args = parser.parse_args()
    try:
        subprocess.run([sys.executable, str(ROOT / EXPORTER), '--check'], check=True)
        version, released_on, payload = release_inputs()
        expected = ''.join(f'{sha256(data).hexdigest()}  {name}\n' for name, data in sorted(payload.items())).encode('utf-8')
        checksum_file = ROOT / CHECKSUMS
        if args.write_checksums:
            checksum_file.write_bytes(expected)
            print(f'Wrote checksums for {len(payload)} inputs (v{version}).')
            return
        if checksum_file.read_bytes() != expected:
            raise ValueError('approved checksums do not match; verify edits before recording a new version')
        print(f'Checked {len(payload)} approved inputs (v{version}).')
        if not args.check:
            write_archive(version, released_on, {**payload, CHECKSUMS: expected})
    except (KeyError, OSError, TypeError, ValueError, subprocess.CalledProcessError) as exc:
        parser.exit(1, f'Brand release: {exc}\n')


if __name__ == '__main__':
    main()
