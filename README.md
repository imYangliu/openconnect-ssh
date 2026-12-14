# Tunless

Tunless（原名 OCH / `openconnect-ssh`）用一个 Go 二进制提供原生 VPN 会话、SSH ProxyCommand 和 SOCKS5/HTTP 混合代理。它面向通过 SSH 访问校内服务器的场景，也可以作为 sing-box 等应用的 VPN 代理出口。

[最新下载](https://github.com/imYangliu/tunless/releases/latest) · [发布说明与流程](docs/releasing.md) · [实验性 Rust 版本 (`tunless-rs`)](https://github.com/imYangliu/tunless-rs)

支持 Windows x64、macOS 和 Linux。增加按配置的连接控制、自动恢复、并发隧道 DNS 和多地址切换。支持 AnyConnect 兼容协议与 aTrust，提供 VPN ping、TCP 端口探测、SOCKS5 UDP、原生端口转发和分阶段诊断。不调用外部 OpenConnect，不为连接创建系统 TUN 或修改系统路由。

### 一条命令配置 VPN

知道网关时，直接输入地址。下面以华东师范大学为例。

```bash
tunless setup vpn.ecnu.edu.cn
tunless config show ecnu
```

Tunless 自动发现协议和认证方式，推导配置名并分配回环代理端口。按提示登录和核对私有证书即可，无需手写 YAML。Windows 解压包中的命令为 `.\bin\tunless.exe`。需要配置 SSH 别名或自启动时可以使用完整向导 `tunless setup`。

### 命令行和可选桌面菜单

```bash
tunless connect campus
tunless status --watch
tunless profile list
tunless logs --tail 20
tunless tray
```

[桌面菜单](docs/desktop.md)支持 Windows 通知区域和 macOS 菜单栏。单独的桌面进程提供状态图标、登录提醒、连接控制、复制代理地址和可选登录自启动。Linux 与无桌面环境只需 CLI。使用说明见[连接控制和状态查询](docs/usage.md)。

## 为什么做 Tunless

部分高校的 VPN 策略会将全局流量导入隧道，影响其他网络访问，并可能与现有工具的 TUN 模式冲突。Tunless 在进程内部维护 VPN 连接，只处理交给它的流量。

- **SSH 固定去向**：指定 VPN 配置，直接通过该 VPN 连接。
- **SSH 自动分流**：按域名、域名后缀或 CIDR 规则选择路径，未匹配直连。
- **混合代理导出**：同一回环端口提供 SOCKS5 TCP、UDP ASSOCIATE、HTTP CONNECT 和普通 HTTP 代理，固定绑定一个 VPN，由调用方负责分流。
- **共享会话**：首次使用时认证，多个连接复用同一 VPN 会话；已选定的 VPN 连接失败时返回错误，不回退直连。
- **分阶段诊断**：`tunless doctor` 检查配置和后台状态，也可按需检查实际分流路径、VPN、目标 TCP、原生 SSH 和转发监听。
- **原生 SSH 端口转发**：通过 Go SSH 客户端直接提供正向、反向 TCP 转发；多个规则可复用同一 SSH 会话，也可直接把 VPN 内服务映射到本机端口。
- **VPN 网络探测**：`tunless ping --via NAME IP_OR_DOMAIN` 发送 ICMP Echo，`tunless tcping --via NAME HOST PORT` 检查 TCP 建连；支持次数、间隔、超时和统计。

## 快速开始

### Windows x64

在已解压的 Windows 包中，打开 PowerShell 并运行 `.\bin\tunless.exe setup`。从源码构建请先安装 Go 1.25.6 或更新版本，执行以下命令。

```powershell
.\scripts\build-windows.ps1
.\build\bin\tunless.exe setup
```

支持用户范围的 DPAPI 状态保存、独立 Edge / Chrome 登录、按用户注册登录任务和 Windows OpenSSH 配置。[Windows 使用与验收说明](docs/windows.md)包含升级、后台管理、离线构建和故障排查步骤。

### macOS 和 Linux

在 macOS 或 Linux 上准备 Go 1.25.6 或更新版本、make，以及 VPN 账号。运行以下命令安装到用户目录：

```bash
git clone https://github.com/imyangliu/tunless.git
cd tunless
bash install.sh --prefix "$HOME/.local"
export PATH="$HOME/.local/bin:$PATH"
tunless --help
```

安装器从当前 checkout 构建，不下载 release，也不安装 OpenConnect。可在[发布页](https://github.com/imYangliu/tunless/releases)检查已发布的标签与预编译包。预编译包对应其标签版本，压缩包包含许可证、完整源代码和 vendored 依赖。旧版 `v0.1.0-alpha.2` 使用外部 OpenConnect，不支持原生命令。

然后运行首次配置向导：

```bash
tunless setup
```

填写网关后，向导会发现支持的认证方式、引导登录、保存私有认证状态，并在服务重新读取状态后检查 VPN 是否就绪。可选择登录时自动启动，以及配置 SSH 别名。私有通道证书需要明确确认，不会自动放行。

配置成功后，日常只需 `ssh <别名>`，或使用向导输出的混合代理地址。服务重启会优先恢复仍有效的认证状态；状态过期时运行 `tunless login --via <配置名>`。密码不会写入 YAML。详细步骤见[使用指南](docs/usage.md)。

## 支持范围

| 项目 | 当前状态 |
| --- | --- |
| AnyConnect | 已用一套实际校园配置验证认证、SSH 登录、固定/自动分流、SOCKS5 和 HTTP CONNECT。 |
| aTrust | 已用一套校园 CAS 配置验证原生会话、SSH 登录、SOCKS5 和 HTTP CONNECT；该环境使用用户确认的精确通道证书固定。 |
| Windows | x64 原生版使用命名管道。已通过隔离的 AnyConnect、aTrust 状态恢复、浏览器 CAS 和 Windows OpenSSH 测试。实际校园网和登录触发仍待验收。 |
| macOS | 已在 Apple Silicon 上运行和验证。 |
| Linux | amd64 交叉编译通过；真实部署需单独验收。 |
| 认证 | 支持已实现的密码认证流程；AnyConnect 可传入已认证 cookie；aTrust CAS 可用 `tunless login` 交互登录。其他 MFA/扫码方式未完整支持。 |
| 代理 | 回环 SOCKS5 TCP CONNECT、UDP ASSOCIATE 和 HTTP 代理；不支持 Fake IP 映射或代理密码认证。UDP 由隔离测试验证，真实网关兼容性需按资源权限验证。 |
| VPN ping | `tunless ping --via NAME IP_OR_DOMAIN` 通过共享会话发送真实 ICMP Echo，支持次数、间隔、超时和统计。aTrust 限 IPv4，需网关允许 ICMP。 |
| TCP 端口探测 | `tunless tcping --via NAME HOST PORT` 通过共享 VPN 检查 TCP 建连，支持次数、间隔、超时和统计，不发送应用数据。 |
| 原生 SSH 转发 | 支持本地正向与远端反向 TCP 转发、私钥、SSH agent、环境变量密码和 known_hosts 校验。使用 Tunless YAML 的 SSH 配置，不读取 OpenSSH 别名。已用隔离 SSH 服务和编译后的 CLI 验证。 |

单个网关验证通过不代表所有高校配置均兼容。已有 TUN、校内 DNS、IPv6 和实际断线恢复仍需按环境验证。

## 文档

- [使用指南](docs/usage.md)：安装、启动、SSH、混合代理、后台服务与故障排查。
- [配置参考](docs/configuration.md)：YAML 字段、规则顺序与 DNS 行为。
- [完整配置示例](examples/config.yaml)和 [SSH 示例](examples/ssh_config.example)。
- [架构说明](docs/architecture.md)与[分流方式](docs/split-tunneling.md)。
- [Feature Map](.agents/skills/verify/features/README.md)和[验证记录](.agents/skills/verify/verification.md)。

当前原生版不兼容旧版外部 OpenConnect CLI 的配置和命令。旧版的网段路由脚本及文档归档在 [legacy/openconnect](legacy/openconnect/README.md)。

## 开发与许可

Windows 在 PowerShell 中运行 `.\scripts\build-windows.ps1 -Check`，Linux 和 macOS 运行 `make check`，完成构建、vet、Go 测试及隔离集成检查，不需要真实 VPN 凭据。贡献约定见 [CONTRIBUTING.md](CONTRIBUTING.md)。

Tunless 原始代码保留 MIT 许可，原生 VPN 依赖包含 GPL/AGPL 代码，组合二进制不能标为仅 MIT。依赖来源与分发材料见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。
