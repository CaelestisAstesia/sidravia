# 快速开始

本文介绍 Windows 与 Linux 图形界面的安装与首次连接。支持的机构与协议见[项目首页](../README.md)。核心包没有图形界面，使用方法见[命令行高级使用](advance.md)。

本文适用于 0.7.0 系列。从旧版升级请先查看[升级范围和步骤](guide.md#更新移动与卸载)。

## 下载与安装

从 [0.7.0-alpha.2 发行页](https://github.com/CaelestisAstesia/sidravia/releases/tag/v0.7.0-alpha.2#选包)按系统、架构和组件组合选包。`amd64` 表示 Intel／AMD 的 x86-64；ARM64 请选择名称中含 `arm64` 的制品。

### Windows

Windows GUI 需要匹配架构的 Microsoft Visual C++ 运行库，例如 [x64 运行库](https://aka.ms/vc14/vc_redist.x64.exe)或 [ARM64 运行库](https://aka.ms/vc14/vc_redist.arm64.exe)。内嵌公告需要系统的 [Microsoft Edge WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/)。内嵌打不开时可以改用浏览器。

- **安装版**（`…-windows-<架构>-setup.msi`）用日常 Windows 账户打开。向导在简体中文用户区域设置下显示中文。阅读并接受许可证后，在组件页选择是否安装图形界面。核心必装，图形界面默认勾选。接着可设置 Windows 登录时启动、加入当前用户的 PATH，以及创建桌面和开始菜单快捷方式。只安装核心时，登录自启会启动后台。装有图形界面时，可在完成页直接打开 Sidravia。已安装受支持的旧版 MSI 时，按[升级步骤](guide.md#更新移动与卸载)直接运行新版安装包。
- **GUI 便携版**（`…-windows-<架构>-gui-portable.zip`）：完整解压到固定、可写的目录，运行 `Sidravia.exe`。保留 `sidravia.layout` 及其他随包文件，不要在 ZIP 内运行或只复制 EXE。

如果登录自启或 PATH 设置未生效，可在安装目录中打开新的 PowerShell，按[系统集成指引](advance.md#windows-自启与-path)查看状态并重试。

安装版将账号配置保存在 `%APPDATA%\Sidravia`，便携版保存在程序目录下的 `config` 文件夹，两者不会自动迁移数据。不要把安装版覆盖到便携目录。完整数据位置见[数据与隐私](privacy.md#数据位置)；从旧版本升级时，请先阅读对应版本的发行说明并备份配置。

### Linux

- **GUI 便携版**（`…-linux-<架构>-gui-portable.tar.xz`；alpha.2 也提供 `.tar.gz`）：先安装[运行依赖](linux-portable.md#运行环境)，完整解压到可写目录，在包根目录运行 `./sidravia_gui`。保留 `lib/`、`data/` 和其他随包文件。
- **系统安装包**使用 [Fedora RPM](linux-rpm.md) 或 [Debian DEB](linux-deb.md)。图形版装好后从应用菜单打开 Sidravia。两种包都使用当前用户的 XDG 目录。

Linux 的自启在登录桌面后生效，自动认证需另行开启。便携版保留程序目录内的数据，具体位置见[数据与隐私](privacy.md#linux)。

### 校验下载

同时下载该版本的 `SHA256SUMS.txt`，与程序包放在同一目录。Windows 在该目录打开 PowerShell，文件名替换为实际下载的名称：

```powershell
Get-FileHash .\sidravia-v0.7.0-alpha.2-windows-amd64-setup.msi -Algorithm SHA256
Get-Content .\SHA256SUMS.txt
```

Linux 可用 `sha256sum <下载文件名>` 计算哈希，与清单中对应项比较；只下载部分资产时无需检查其他未下载项。两者应完全一致，十六进制字母大小写不影响比较。不一致时暂勿运行。

## 第一次连接

1. 接入需要认证的校园网络，退出官方客户端及其他认证客户端。
2. 打开 Sidravia，点击侧栏的「配置」，再点击「添加配置」。没有侧栏时，从「设置 → 连接配置」进入。
3. 选择「吉林大学」，填写校园网账号和密码。网卡通常保留「自动选择网卡」；电脑有多个网络接口时，可按需指定校园网络对应的网卡与 IPv4 地址。
4. 点击「保存修改」，在确认窗口选择「保存并连接」。
5. 等待界面显示认证成功，再打开网页确认网络可用。若认证失败，或认证成功后仍无法访问网页，请参阅[常见问题](troubleshooting.md)。

默认使用系统密钥环保存密码。需要改用本地明文或密钥环提示异常时，查看[密码保存说明](privacy.md#账号与密码)。

## 以后怎么用

首次手动连接成功后，可按需在设置中开启：

- **启动时自动登录**：后台启动并取得网络状态后，使用「连接配置」中选中的配置自动认证；开启开关不会立即发起连接。
- **自动重连**：在普通模式下遇到断线或可恢复错误时自动重试。修改对下次连接生效；需要立即应用时，断开后重新连接。
- **自动启动**：在「启动与窗口」中选择「图形界面和后台」或「仅后台」。图形界面启动时是否隐藏，由「启动时隐藏到托盘」决定。如需后台自动认证，还应开启「启动时自动登录」，并关闭其他认证客户端的自启。

默认点击关闭按钮会隐藏到托盘，连接继续保持。可通过托盘菜单重新打开窗口；要退出界面，选择「退出」。若后台由其他入口启动，请先在首页断开连接，或通过原入口停止后台。

更多设置见[使用指南](guide.md)，连接或网页访问异常时见[常见问题](troubleshooting.md)。
