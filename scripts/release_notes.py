"""Render Chinese release notes from a version-specific summary or the actual diff."""
from pathlib import Path
import re
import subprocess


def git(*args):
    return subprocess.check_output(["git", *args], text=True).strip()


def previous_tag(target):
    result = subprocess.run(
        ["git", "describe", "--tags", "--abbrev=0", "--first-parent",
         "--match", "v[0-9]*", "--exclude", "*-*", target + "^"],
        capture_output=True, text=True,
    )
    name = result.stdout.strip()
    return name if re.fullmatch(r"v[0-9]+\.[0-9]+\.[0-9]+", name) else ""


def changes(previous, target):
    revision = f"{previous}..{target}" if previous else target
    subjects = git("log", "--no-merges", "--format=%h %s", "-n", "12", revision).splitlines()
    if not subjects:
        subjects = git("log", "-1", "--format=%h %s", target).splitlines()
    areas = {
        "internal/vpn/": "VPN 会话与网络连接", "internal/cli/": "命令行",
        "internal/desktop/": "桌面菜单", "internal/config/": "配置",
        "internal/setup/": "首次设置", "internal/proxy/": "代理",
        "internal/daemon/": "后台服务", "internal/service/": "服务管理",
        "internal/forward/": "端口转发", "internal/routing/": "分流",
        "internal/authstate/": "登录状态", "internal/browser/": "浏览器登录",
        "docs/": "使用文档", ".github/": "构建与发布", "scripts/": "打包脚本",
    }
    paths = git("diff", "--name-only", previous, target).splitlines() if previous else []
    topics = [label for prefix, label in areas.items() if any(p.startswith(prefix) for p in paths)]
    intro = "本次更新涉及" + "、".join(topics) + "。" if topics else "本次版本的代码变更如下。"
    # Keep commit subjects as literal text, not contributor-supplied Markdown.
    items = ["- `" + s.replace("`", "ˋ") + "`" for s in subjects]
    return intro + "\n\n## 主要变更\n\n" + "\n".join(items)


def archive_names(version):
    return {
        "Windows x64": f"tunless-{version}-windows-x86_64.zip",
        "macOS Apple Silicon": f"tunless-{version}-darwin-arm64.tar.gz",
        "Linux x86_64": f"tunless-{version}-linux-x86_64.tar.gz",
    }


def render(repo, version, target, assets):
    base = f"https://github.com/{repo}"
    download = f"{base}/releases/download/{version}"
    previous = previous_tag(target)
    path = Path("docs/releases") / f"{version}.md"
    summary = path.read_text(encoding="utf-8").strip() if path.is_file() else ""
    if not summary:
        summary = changes(previous, target)
    names = archive_names(version)
    if not set(names.values()).issubset(assets):
        raise ValueError("Expected all three platform archives before writing notes")
    links = "\n".join(f"| {platform} | [{name}]({download}/{name}) |" for platform, name in names.items())
    checks = "SHA256SUMS.txt"
    caption = "各平台 SHA-256 校验清单"
    if checks not in assets:
        checks = names["Windows x64"] + ".sha256"
        caption = "Windows ZIP 的 SHA-256 校验文件"
    if checks not in assets:
        raise ValueError("Missing release checksums")
    changelog = f"{base}/compare/{previous}...{version}" if previous else f"{base}/commits/{version}"
    return f"""{summary}

## 下载与使用

| 平台 | 下载 |
| --- | --- |
{links}

[{caption}]({download}/{checks})。请选择上表中对应平台的压缩包，GitHub 自动生成的 Source code 仅包含源码。

解压后进入包含 `bin` 的目录。首次使用时将下方的示例域名替换为自己的 VPN 网关，按提示登录并核对证书。

- **Windows** 在 PowerShell 中运行 `.\\bin\\tunless.exe setup vpn.example.edu`。需要托盘时打开 `bin\\tunless-tray.exe`。
- **macOS / Linux** 在终端运行 `./bin/tunless setup vpn.example.edu`。macOS 用户也可以打开 `Tunless.app`。

## 升级提示

1. 已在使用原生版的用户请先保存工作，退出桌面菜单并运行旧版 `tunless stop`。停止后台会中断正在使用的连接。
2. 保留原有 YAML 和认证目录，将新程序放到原安装位置。运行 `tunless service start`，再用 `tunless status` 检查状态。认证过期时执行 `tunless login --via 配置名`。
3. 从依赖外部 OpenConnect 的旧版 alpha 迁移时，请重新运行 `tunless setup`。旧配置与原生版不兼容。

[使用指南]({base}/blob/{version}/docs/usage.md) · [Windows 指南]({base}/blob/{version}/docs/windows.md) · [桌面菜单]({base}/blob/{version}/docs/desktop.md) · [完整变更]({changelog})
"""
