# 快速开始

本文介绍 Windows 与 Linux 图形界面的安装与首次连接。支持的机构与协议见[项目首页](../README.md)。核心包没有图形界面，使用方法见[命令行高级使用](advance.md)。

本文适用于 0.8.0-alpha.1。从旧版升级请先查看[升级范围和步骤](installation.md#升级前的准备)。

## 下载与安装

从[发行页](https://github.com/CaelestisAstesia/sidravia/releases)下载与你的系统和处理器架构匹配的包。x86_64 在文件名中写作 `amd64` 或 `x86_64`，ARM64 写作 `arm64` 或 `aarch64`。

| 使用场景 | 选择的包 | 文件名特征 |
| --- | --- | --- |
| Windows 日常使用 | 用户安装版 | `-amd64-setup.msi` 或 `-arm64-setup.msi` |
| Windows 由系统服务运行后台 | 系统安装版 | `-system-setup.msi` |
| Fedora 桌面 | RPM 图形界面版 | `sidravia-…rpm` |
| Debian 桌面 | DEB 图形界面版 | `sidravia_…deb` |
| 解压到自选目录使用 | 图形界面便携版 | Windows 选 `-gui-portable.zip`，Linux 选 `-gui-portable.tar.xz` |

文件名含 `core` 的包只提供命令行工具和认证后台。需要图形界面时请选择上表中的包。

### 校验下载

<details>
<summary>安装前校验下载文件的 SHA-256</summary>

同时下载该版本的 `SHA256SUMS.txt`，与程序包放在同一目录。Windows 在该目录打开 PowerShell，文件名替换为实际下载的名称：

```powershell
Get-FileHash .\sidravia-v0.8.0-alpha.1-windows-amd64-setup.msi -Algorithm SHA256
Get-Content .\SHA256SUMS.txt
```

Linux 在下载目录打开终端，将下面的文件名替换为实际下载的名称。

```bash
sha256sum sidravia-v0.8.0-alpha.1-linux-amd64-gui-portable.tar.xz
```

将计算结果与清单中同名文件的 SHA-256 对照。两者应完全一致，十六进制字母大小写不影响比较。不一致时暂勿运行。

</details>

### Windows

完整的 Windows GUI 包已包含所需的 Microsoft Visual C++ 运行库。内嵌公告需要系统的 [Microsoft Edge WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/)。内嵌打不开时可以改用浏览器。

- **用户安装版**（`…-windows-<架构>-setup.msi`）用日常 Windows 账户打开。向导在简体中文用户区域设置下显示中文。阅读并接受许可证后，在组件页选择是否安装图形界面。核心必装，图形界面默认勾选。接着可设置 Windows 登录时启动、加入当前用户的 PATH，以及创建桌面和开始菜单快捷方式。只安装核心时，登录自启会启动后台。装有图形界面时，可在完成页直接打开 Sidravia。已安装受支持的旧版用户安装包时，按[升级步骤](installation.md#更新现有安装)直接运行新版安装包。
- **系统安装版**（`…-windows-<架构>-system-setup.msi`）适用于 x86_64 和 ARM64。认证后台作为 Windows 服务独立运行。使用本地管理员本人的账户打开安装包并确认提权。首次打开 GUI，看到「后台待授权」后，在设置中选择「授权管理」，核对账户并确认。启动后台后再保存连接配置。日常启停无需提权。要在开机时自动认证，请按[后台管理与自动启动](guide.md#后台管理与自动启动)分别设置服务启动和自动登录。
- **GUI 便携版**（`…-windows-<架构>-gui-portable.zip`）：完整解压到固定、可写的目录，运行 `Sidravia.exe`。保留 `sidravia.layout` 及其他随包文件，不要在 ZIP 内运行或只复制 EXE。

升级时请使用与原安装范围相同的 MSI。切换范围需要先卸载原版。卸载系统安装版前请按[系统服务维护](manager.md#系统服务维护)停止服务并撤销授权。

用户安装版的登录自启或 PATH 设置未生效时，可在安装目录中打开新的 PowerShell，按[系统集成指引](advance.md#windows-自启与-path)查看状态并重试。

系统安装版按管理员账户独立保存配置，不会导入桌面账号。用户安装版将账号配置保存在 `%APPDATA%\Sidravia`，便携版保存在程序目录下的 `config` 文件夹，切换时请按[安装方式切换步骤](installation.md#切换安装方式)操作。不要把安装版覆盖到便携目录。完整数据位置见[数据与隐私](privacy.md#数据位置)；从旧版本升级时，请先阅读对应版本的发行说明并备份配置。

### Linux

- **GUI 便携版**（`…-linux-<架构>-gui-portable.tar.xz`）：先安装[运行依赖](linux-portable.md#运行环境)，完整解压到可写目录，在包根目录运行 `./sidravia_gui`。保留 `lib/`、`data/` 和其他随包文件。
- **系统安装包**使用 [Fedora RPM](linux-rpm.md) 或 [Debian DEB](linux-deb.md)。图形版装好后从应用菜单打开 Sidravia。两种包都使用当前用户的 XDG 目录。

Linux 桌面自启在登录桌面后生效，自动认证需另行开启。便携版保留程序目录内的数据，具体位置见[数据与隐私](privacy.md#linux)。

## 第一次连接

1. 接入需要认证的网络，退出其他认证客户端。
2. 在侧栏打开「配置」，点击「添加配置」。窄窗口可从「设置 → 连接配置」进入。
3. 选择[机构](../README.md#协议与机构支持)，填写账号和密码。配置名称可选，例如「有线网络」。通常保留「自动选择网卡」。

   ![添加配置时填写机构、账号和密码，并确认密码保存方式](images/add-connection.png)

   **保存前请确认密码保存方式。** 便携版的新配置默认明文保存密码，复制目录也会复制密码。普通安装版默认使用系统密钥环。Windows 系统安装版只使用服务账户的 Windows 凭据管理器。详见[账号与密码](privacy.md#账号与密码)。

4. 点击「保存修改」，在确认窗口选择「保存并连接」。
5. 仪表盘显示「已连接」后，打开网页确认网络可用。若连接失败或网页仍打不开，请查看[常见问题](troubleshooting.md)。

![认证成功后，宽屏和窄屏仪表盘均显示已连接和实际使用的网卡](images/dashboard-light.png)

## 以后怎么用

首次手动连接成功后，可按需在设置中开启：

- **启动时自动登录**：后台启动并取得网络状态后，使用「连接配置」中选中的配置自动认证；开启开关不会立即发起连接。
- **自动重连**：在普通模式下遇到断线或可恢复错误时自动重试。修改对下次连接生效；需要立即应用时，断开后重新连接。
- **自动启动**：Windows 系统安装版请使用「开机自动启动后台」。其他安装方式可在「启动与窗口」中选择「图形界面和后台」或「仅后台」。图形界面启动时是否隐藏，由「启动时隐藏到托盘」决定。如需后台自动认证，还应开启「启动时自动登录」，并关闭其他认证客户端的自启。

默认点击关闭按钮会隐藏到托盘，连接继续保持。可通过托盘菜单重新打开窗口；要退出界面，选择「退出」。若后台由其他入口启动，请先在首页断开连接，或通过原入口停止后台。

更多设置见[使用指南](guide.md)，连接或网页访问异常时见[常见问题](troubleshooting.md)。
