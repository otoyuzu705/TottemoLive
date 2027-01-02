"""Write THIRD_PARTY_LICENSES.txt: notices for everything compiled into the distributed app.

Run after `npm ci`. --check only compares the committed file with the current dependencies.
"""
import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import sys

TARGETS = [('windows', 'amd64'), ('darwin', 'amd64'), ('darwin', 'arm64')]
# 画面のビルドに実際に入るnpmパッケージ(ほかはビルド時だけ使う)。
# 変えるときは `npx vite build --sourcemap` のsourcesで確かめる。
NPM_PACKAGES = ['svelte', 'esm-env', 'clsx']
LICENSE_FILE = re.compile(r'^(licen[sc]e|copying|notice|patents)([.\-_].*)?$', re.IGNORECASE)
RULE = '=' * 80


def license_texts(directory, top):
    """directory から top まで上り、途中のフォルダにある利用条件のファイルも集める。"""
    found = {}
    while True:
        for path in sorted(directory.iterdir()):
            if path.is_file() and LICENSE_FILE.match(path.name):
                found[path.relative_to(top).as_posix()] = read(path)
        if directory == top:
            return found
        directory = directory.parent


def read(path):
    lines = path.read_text(encoding='utf-8-sig').splitlines()
    return '\n'.join(line.rstrip() for line in lines).strip('\n')


def go_components(root):
    template = '{{with .Module}}{{if not .Main}}{{.Path}}\t{{.Version}}\t{{.Dir}}\t{{$.Dir}}{{end}}{{end}}'
    modules = {}
    for goos, goarch in TARGETS:
        # macOSのcgoパッケージも一覧に入れるため CGO_ENABLED=1 にする(listだけなのでCコンパイラは使わない)
        env = {**os.environ, 'GOOS': goos, 'GOARCH': goarch, 'CGO_ENABLED': '1'}
        out = subprocess.run(
            ['go', 'list', '-e', '-deps', '-tags', 'desktop,production', '-f', template, '.'],
            cwd=root, env=env, check=True, capture_output=True, text=True, encoding='utf-8').stdout
        for line in filter(None, out.splitlines()):
            path, version, module_dir, package_dir = line.split('\t')
            if not module_dir or not package_dir:
                sys.exit(f'{path}: source is not available; run `go mod download` first')
            texts = modules.setdefault((path, version), {})
            texts.update(license_texts(Path(package_dir), Path(module_dir)))
    goroot = subprocess.run(['go', 'env', 'GOROOT'], cwd=root, check=True, capture_output=True, text=True).stdout.strip()
    yield 'Go standard library and runtime', {'LICENSE': read(Path(goroot) / 'LICENSE')}
    for (path, version), texts in sorted(modules.items()):
        yield f'{path} {version}', texts


def npm_components(root):
    for name in NPM_PACKAGES:
        directory = root / 'frontend/node_modules' / name
        version = json.loads((directory / 'package.json').read_text(encoding='utf-8'))['version']
        yield f'{name} {version} (npm)', license_texts(directory, directory)


def render(root):
    parts = ['TottemoLive に組み込まれている第三者のソフトウェアとデータの著作権表示・利用条件です。\n'
             'FFmpeg と Demucs は同梱していないため、含みません。\n'
             'このファイルは scripts/third-party-licenses.py で生成します。']
    components = [('MIT KEMAR HRTF measurements (data)', {'NOTICE.md': read(root / 'assets/hrir/NOTICE.md')}),
                  *go_components(root), *npm_components(root)]
    for name, texts in components:
        if not texts:
            sys.exit(f'{name}: no license file found')
        parts.append(f'{RULE}\n{name}\n{RULE}')
        for file, text in sorted(texts.items()):
            parts.append(f'[{file}]\n\n{text}' if len(texts) > 1 else text)
    return '\n\n'.join(parts) + '\n'


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--check', action='store_true')
    args = parser.parse_args()
    root = Path(__file__).resolve().parent.parent
    output = root / 'THIRD_PARTY_LICENSES.txt'
    text = render(root)
    if not args.check:
        output.write_text(text, encoding='utf-8', newline='\n')
    elif not output.is_file() or output.read_text(encoding='utf-8') != text:
        sys.exit('THIRD_PARTY_LICENSES.txt is out of date; run `python scripts/third-party-licenses.py`')


if __name__ == '__main__':
    main()
