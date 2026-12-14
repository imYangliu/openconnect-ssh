# Tunless · Windows x64

## 首次运行

从包含 Windows 支持的源码构建，或把完整 ZIP 解压到本地固定目录。请使用日常登录的 Windows 账号。在解压目录打开 PowerShell。

```powershell
.\bin\tunless.exe --version
.\bin\tunless.exe --help
.\bin\tunless.exe setup vpn.ecnu.edu.cn
.\bin\tunless.exe config show ecnu
```

上例为华东师范大学。使用其他网关时替换域名即可。快捷模式按域名推导名称、自动选择端口，无需编辑 YAML。添加其他 VPN 可用 `.\bin\tunless.exe add vpn.example.edu --name lab`。想选择 SSH 别名或自启动时，使用不带网关的完整向导 `.\bin\tunless.exe setup`。

向导询问 VPN 网关、配置名、认证方式和代理端口。输入学校公布的 HTTPS 地址。密码在控制台隐藏输入。使用 aTrust CAS 时，Tunless 会启动单独的 Edge 或 Chrome 窗口。若网关要求确认证书，先通过学校提供的信息核对指纹。登录成功后，向导会启动后台，验证新后台可以恢复登录，再提供可选的 SSH 配置。

- 自动查找顺序是 Edge、Chrome 和 Chromium。可用 `--browser 'C:\路径\chrome.exe'` 显式指定。
- 快捷模式下，`vpn.ecnu.edu.cn` 的默认配置名是 `ecnu`。向导默认保留独立的浏览器登录目录，使用 `setup --no-remember` 可改为临时目录。单独运行 `login` 默认使用临时目录，添加 `--remember` 才复用浏览器状态。
- 自动登录任务和 SSH 配置都会在交互式向导中征求选择。只想手动启动时，在自启动问题选 `n`。使用 `setup --no-start` 可完成首次认证而不启动后台。
- 若要只改自己的 YAML，可以从 `examples\config.yaml` 开始。示例中的地址无法直接登录。配置前台与后台必须使用同一份 `--config`。

## 可选系统托盘

双击 `bin\tunless-tray.exe` 或运行 `.\bin\tunless.exe tray`。桌面菜单不需要管理员权限，首次启动不会自动注册登录任务。菜单的登录启动开关只管理托盘。后台的登录任务可单独安装。完整说明见 [桌面菜单](desktop.md)。

## 日常使用

以下示例使用默认路径和名为 `campus` 的配置。请按实际名称替换。已有其他版本时先检查当前终端指向的程序。升级前请停止旧后台，保留配置和认证目录。

```powershell
.\bin\tunless.exe status --text
.\bin\tunless.exe status --json
.\bin\tunless.exe status --watch --count 3
.\bin\tunless.exe profile list
.\bin\tunless.exe logs --tail 20
.\bin\tunless.exe doctor --json
.\bin\tunless.exe login --via campus --remember
.\bin\tunless.exe service status
```

`status` 只显示会话快照。`idle` 表示当前还没有会话，首次连接才会建立隧道。需要确认真实连通性时，请用自己的已授权主机和端口代替示例值。

```powershell
.\bin\tunless.exe doctor --via campus server.example.edu 22
.\bin\tunless.exe tcping --via campus --count 2 server.example.edu 22
```

代理只绑定回环地址。具体端口以向导输出为准。将需要通过 VPN 访问的应用单独指向该 SOCKS5 或 HTTP 代理。Tunless 不修改系统代理或路由。

## 后台与登录自启动

| 命令 | 作用 |
| --- | --- |
| `tunless.exe serve` | 在前台运行，共享 VPN 会话。 |
| `tunless.exe service start` | 启动当前用户的后台进程，已运行时直接返回。 |
| `tunless.exe service install` | 为当前用户和配置注册登录任务，并立即启动后台。 |
| `tunless.exe service status` | 分别显示任务是否已注册、后台是否正在响应。 |
| `tunless.exe service restart` | 停止并重新启动后台，已建立的连接会中断。 |
| `tunless.exe service uninstall` | 只移除该配置的登录任务，当前后台保持运行。 |
| `tunless.exe stop` | 停止当前后台，保留配置、登录任务和可复用认证。 |
| `tunless.exe logout --via campus` | 关闭该 VPN 并清除其原生认证，保留专用浏览器的 SSO 状态。 |

登录任务使用 Windows 任务计划程序的交互用户令牌，不保存 Windows 密码。任务名形如 `Tunless-dev.tunless.…`。动作使用安装时的可执行文件和配置绝对路径运行 `service start`。需要移动程序时，先在旧位置执行 `service uninstall` 和 `stop`，再从新位置安装。遇到组织策略限制时，可以手动运行 `service start`。若已有同名任务，安装不会覆盖它。

## 目录与认证

| 路径 | 内容 |
| --- | --- |
| `%LOCALAPPDATA%\tunless\config.yaml` | 默认配置。 |
| `%LOCALAPPDATA%\tunless\auth\` | `auth_state_file: auto` 对应的 DPAPI 密文、独占锁和已确认的通道证书。 |
| `%LOCALAPPDATA%\tunless\browser\` | 选择保留的 Tunless 专用浏览器配置，和个人浏览器隔离。 |
| 配置目录下的 `run\service.log` | 手动或登录任务启动后台时的日志。自定义 `socket` 时日志放在该路径的父目录。 |
| `%USERPROFILE%\.ssh\tunless.d\` | 仅在用户选择配置 SSH 后创建的别名文件。 |

认证状态使用 [Windows 用户范围 DPAPI](https://learn.microsoft.com/en-us/windows/win32/api/dpapi/nf-dpapi-cryptprotectdata)，密文中包含与网关和身份绑定的原生认证数据。密码和单次 CAS 回调不会写入状态。请勿把这些文件当作可移植配置，也不要上传浏览器目录或认证目录。用户配置、状态、受信证书和浏览器 SSO 有不同的生命周期。更换设备后建议重新认证。若之前使用预览版，可继续通过 `--config` 指向原 YAML。手写的 profile 不含 `auth_state_file` 时，仍按原约定只在内存中保留认证。

Windows 使用按用户和配置隔离的本地命名管道。`socket` 在 Windows 上用来确定管道名称和运行目录，不需要真正创建 `.sock` 文件。不要把私有运行目录指向公开共享目录、文件链接或网络盘。

## SSH

向导可以将受管别名写到 `.ssh\tunless.d\`，并在主配置的 Host 段之前加入 Include。重复别名会报错，保留已有配置。使用 Windows OpenSSH 客户端验证，示例别名为 `campus-server`。

```powershell
ssh.exe -G campus-server | Select-String 'hostname|user |proxycommand'
ssh.exe campus-server
```

`ssh.exe` 负责 SSH 用户认证和主机密钥检查。Tunless 的原生 `forward` 另读 YAML 的 `ssh` 和 `forwards`，支持私钥、环境变量密码和本地 SSH agent。配置 Windows 路径时可用 YAML 单引号或正斜杠。

## 从源码构建

需要 Windows x64、Go 1.25.6 或更新版本和 PowerShell。仓库源码在项目根目录中，压缩包的源码在 `source\`。从源码根目录执行以下命令。

```powershell
.\scripts\build-windows.ps1
.\build\bin\tunless.exe --help
```

脚本默认执行本地回环测试。可用 `-Check` 运行 vet 和完整 Go 测试。若本机安装了浏览器和任务计划程序，可额外打开以下隔离测试。测试使用本地 HTTPS 模拟网关和临时目录，并通过 [TASK_VALIDATE_ONLY](https://learn.microsoft.com/en-us/windows/win32/taskschd/taskfolder-registertask) 校验任务 XML，不会注册登录任务。

```powershell
$env:TUNLESS_TEST_BROWSERS = '1'
$env:TUNLESS_TEST_SCHEDULER = '1'
.\scripts\build-windows.ps1 -Check
```

若不能运行 PowerShell 脚本，在源码根目录手动构建即可。完整包内含 vendor 依赖，有匹配的本机工具链即可离线构建。

```powershell
$env:GOOS = 'windows'
$env:GOARCH = 'amd64'
$env:CGO_ENABLED = '0'
$env:GOWORK = 'off'
go build -trimpath -buildvcs=false -o .\build\bin\tunless.exe ./cmd/tunless
go build -trimpath -buildvcs=false '-ldflags=-H=windowsgui' -o .\build\bin\tunless-tray.exe ./cmd/tunless-tray
```

维护者在干净的 Git 检出中使用 `-Check -Package -Version v0.1.0` 打包。输出位于 `dist\`。使用 `Get-FileHash -Algorithm SHA256` 对照同名的 `.sha256` 文件。打包不签名，也不发布 GitHub Release。

## 真实环境验收清单

隔离测试不连接学校网关。正式验收请在本人有权使用的网络和账号下操作。

1. 验证网关、域和证书，按实际认证方式完成 `setup`。检查向导确认后台恢复成功。
2. 检查 `status` 和 `doctor`，通过一个明确允许的校内目标验证 SSH 及代理访问。
3. 选择没有重要活动连接的时段执行 `service restart`，确认有效缓存可复用，过期时提示重新登录。
4. 若选择自启动，在下次正常注销再登录后检查 `service status` 和真实连接。卸载后确认只移除对应的任务。
5. 需要验证退出时再执行 `logout`，确认原生缓存已清除。记录结果时请去除账号、域名、地址和认证信息。
