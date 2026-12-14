# Tunless 桌面菜单

Tunless 保留完整的命令行接口。Windows 通知区域和 macOS 菜单栏使用独立进程连接后台。无需打开菜单即可使用 SSH、原生端口转发和代理。关闭菜单不会断开已建立的连接。

## 启动

Windows 在固定目录解压，保留 `bin\tunless.exe` 与 `bin\tunless-tray.exe` 的相邻位置。双击 `tunless-tray.exe` 或在 PowerShell 中运行下列命令。

```powershell
.\bin\tunless.exe tray
.\bin\tunless.exe status --watch
```

Windows 可能把新图标放在任务栏的隐藏图标区域。单击或右击 Tunless 的圆环图标打开菜单。每个配置文件只会启动一个托盘进程。

macOS 使用对应架构的 `Tunless.app`，或将它与 `bin` 放在同一级目录，执行 `./bin/tunless tray`。应用包自带 CLI。如果使用其他 YAML，请为 CLI 和菜单指定相同的绝对路径，例如 `tunless tray --config /absolute/path/config.yaml`。请勿把应用放在临时挂载盘或稍后会移走的目录中。

尚无配置时，点击“运行配置向导”。密码登录和配置向导使用本机终端，macOS 可能询问是否允许打开“终端”。CAS 登录由 Tunless 的独立浏览器窗口完成。不要向别人发送密码、验证码或回调链接。

## 菜单操作

| 图标或操作 | 含义 |
| --- | --- |
| 绿色圆环 | 后台报告会话就绪。独立目标是否可访问还需按需诊断。 |
| 橙色圆环 | 连接中、网络离线、重连或正在断开。 |
| 红色圆环 | 认证已失效、缺失或连接失败。 |
| 灰色圆环 | 空闲、主动暂停、已登出、未配置或后台未启动。 |
| 连接 | 按需启动后台并复用有效的原生认证。 |
| 断开并暂停 | 仅暂停选中的 VPN，保留认证。再次连接或重启后台后可恢复。 |
| 重新连接 | 重建选中的会话，会中断该配置的现有连接。 |
| 登录认证 | 处理需要交互的登录；认证失效仅提醒一次，恢复后才会重新提醒。 |
| 重新认证 | 对就绪会话运行 `tunless login --fresh`，主动替换会话并跳过磁盘认证缓存。 |
| 复制代理地址 | 复制选中监听器的实际地址，例如 `127.0.0.1:10808`，可用作 SOCKS5 或 HTTP 代理。 |
| 打开配置文件、打开事件日志 | 使用系统文本编辑器。编辑后运行 `tunless service restart` 加载新配置。 |
| 登录时启动托盘 | 仅为当前用户注册或移除桌面菜单，默认关闭。后台自启动由 `tunless service install` 单独控制。 |
| 退出托盘 | 只结束菜单进程。停止后台请用 `tunless service stop`。 |

一个配置直接显示操作，多个配置分别显示子菜单。图标优先提示需要登录或异常的配置。状态约每两秒更新一次，面板里的上下行数字是本次后台运行期间累计的应用数据量。`tunless status --watch` 同时显示实时速率。系统关闭通知或开启专注模式后，仍可通过菜单和 CLI 查看状态。

## 升级与回退

升级时先退出正在运行的旧托盘，再用旧版 CLI 停止后台，备份旧程序，保留原配置、证书和认证目录。将新版程序换到固定位置，运行 `tunless service start` 和 `tunless connect 配置名`。有旧版登录项时，保持安装位置不变。要更换位置，请先取消对应的登录项。若需回退，先停止新版，再恢复旧版程序。新旧后台不能同时占用相同管道、代理端口或认证文件。

## 构建与验证

Windows 在源码根目录执行 `.\scripts\build-windows.ps1 -Check`。测试不会开启自启动或修改个人 SSH。macOS 运行 `bash scripts/build-macos.sh arm64` 或 `bash scripts/build-macos.sh amd64`，产物为 `build/macos-架构/Tunless.app` 和同目录的 `bin/tunless`。在原生 Mac 上脚本会进行本地临时签名、检查 plist 并运行同架构菜单自测。

本地交叉构建没有 Apple Developer ID 签名或公证，macOS 可能限制打开。请在可信的 Mac 上从附带的源码构建和验证。不要关闭系统安全检查。
