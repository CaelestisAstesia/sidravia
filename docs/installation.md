# 安装、更新与卸载

## 下载

本文对应 `0.6.0-alpha.1`。下载前请在 [GitHub Releases](https://github.com/CaelestisAstesia/sidravia/releases) 核对版本号；当前公开列表中的早期版本使用各自的发行说明。

Sidravia 提供两种组件组合：

- **图形版（GUI）**：包含图形界面和认证核心，也可以使用命令行工具。
- **核心版（Core）**：不包含图形界面，适用于终端、脚本和后台运行。使用方法见[命令行使用手册](cli.md)。

### 选择软件包

| 系统 | 安装方式 | 软件包 |
| --- | --- | --- |
| Windows | 安装版 | `.msi` |
| Windows | 便携版 | `.zip` |
| Fedora | 系统安装 | `.rpm` |
| Debian | 系统安装 | `.deb` |
| Linux | 便携版 | `.tar.xz` 或 `.tar.gz` |

日常桌面使用推荐安装版。无需系统安装时，可选择便携版。

文件名中的 `amd64`、`x86_64` 和 x64 均指 x86-64 架构；`arm64` 和 `aarch64` 均指 ARM64 架构。

Windows 安装包可在安装时选择组件。其他软件包通过文件名或包名区分图形版与核心版。

### 校验下载

发行版提供 `SHA256SUMS.txt` 校验清单，可用于检查下载文件的完整性。

以下命令中的 `PACKAGE_FILE` 替换为下载文件的完整名称（含扩展名）。Windows 用户可在下载目录的 PowerShell 中执行：

```powershell
Get-FileHash ".\PACKAGE_FILE" -Algorithm SHA256
```

Linux 用户可在终端中执行：

```sh
sha256sum "PACKAGE_FILE"
```

将命令输出的 SHA-256 摘要与校验清单中的对应记录比较。若不一致，请重新下载。

## Windows

Windows 图形版已包含所需的 Visual C++ 运行库，无需另行安装。

在应用内查看机构公告需要 [Microsoft Edge WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/)，不影响网络认证功能的使用。

### 安装版

打开下载的 MSI 安装包，按安装向导完成安装。Sidravia 安装在当前用户账户下，通常无需管理员权限。

默认安装图形界面和核心组件，也可以选择仅安装核心组件。

未经过 Windows 代码签名的安装包可能触发系统安全提示。请确认软件包来自项目的发行页面，并核对下载文件的校验值。

安装完成后，可从开始菜单打开 Sidravia。仅安装核心组件时，在程序安装目录打开 PowerShell 查看命令帮助：

```powershell
.\sidraviactl.exe --help
```

### 便携版

将 ZIP 文件完整解压至当前用户可写的目录。

图形版可双击 `Sidravia.exe`。核心版在解压目录打开 PowerShell：

```powershell
.\sidraviactl.exe --help
```

请保留随包文件与目录，不要单独移动可执行文件或直接在压缩包内运行程序。

便携版的配置和日志主要保存在程序目录内，与安装版分别管理。

## Linux

### Fedora

选择与系统架构匹配的 RPM：

- `sidravia`：图形版。
- `sidravia-core`：核心版。

在下载目录中执行：

```sh
sudo dnf install "./PACKAGE_FILE"
```

依赖由 DNF 安装。

图形版可从应用菜单启动，命令行工具可直接通过 `sidraviactl` 使用。

### Debian

选择与系统架构匹配的 DEB：

- `sidravia`：图形版。
- `sidravia-core`：核心版。

在下载目录中执行：

```sh
sudo apt install "./PACKAGE_FILE"
```

依赖由 APT 安装。

图形版可从应用菜单启动，命令行工具可直接通过 `sidraviactl` 使用。

RPM 和 DEB 的图形版与核心版不能同时安装。如需切换组件，请先卸载原软件包，再安装所需的软件包。

### 便携版

Linux 图形便携版需要系统提供相应的图形运行库和密钥环支持。

以 Fedora 为例，可通过以下命令安装运行依赖：

```sh
sudo dnf install gtk3 libayatana-appindicator-gtk3 webkit2gtk4.1 libsecret
```

核心版不需要图形运行库，但仍需要 libsecret。使用系统密钥环保存密码时，还需要当前用户会话中有可用的 Secret Service 服务。

将归档完整解压至当前用户可写的目录：

```sh
tar -xf "PACKAGE_FILE"
```

上述命令同样适用于 `.tar.gz` 文件。

进入解压后的程序目录，启动图形界面：

```sh
./sidravia_gui
```

核心版可在同一目录查看命令帮助：

```bash
./sidraviactl --help
```

请使用普通用户账户运行 Sidravia，无需以 root 身份启动。

## 首次连接

先接入需要认证的网络，退出其他正在运行的网络认证客户端。

### 图形版

1. 打开 Sidravia，在首页选择「添加配置」。已有所需配置时，直接从首页开始连接。
2. 选择当前网络所属的机构，填写账号和密码。网卡通常保留「自动选择可用网卡」。
3. 点击「保存修改」，再选择「保存并连接」。
4. 首页显示「已连接」后，尝试访问网络。需要停止认证时，在首页选择「断开连接」，已保存的配置可以继续使用。

其他设置见[图形界面使用手册](guide.md#第一次连接)。

### 核心版

以下命令以 Linux 系统安装版为例。Linux 便携版在程序目录打开终端，将每条命令开头的 `sidraviactl` 换成 `./sidraviactl`。Windows 在程序目录打开 PowerShell，换成 `.\sidraviactl.exe`；后面的参数相同。

首次使用独立后台时，在交互式终端创建配置。此操作可按需启动后台：

```bash
sidraviactl config create
```

在「配置 ID」提示处自选一个尚未使用的 ID，记下供后续连接使用。按提示选择机构、输入账号，确认自动登录、自动重连和网卡选择，最后在隐藏输入提示处输入密码。

已有配置时可跳过创建。后台启动时，启用了自动登录的配置可能已开始认证。后台运行后，可分别查看保存的配置 ID 和本次后台中的会话 ID：

```bash
sidraviactl config list
```

```bash
sidraviactl auth list
```

将 `CONFIGURATION_ID` 换成刚创建或从列表中选定的配置 ID。目标配置已在认证时，直接查询其会话。当前后台只允许一个活动认证会话；如需切换，先按下文停止原会话。

```bash
sidraviactl auth start --config CONFIGURATION_ID
```

将 `SESSION_ID` 换成启动结果或会话列表中的会话 ID。查询结果显示「已认证」（`authenticated`）时，认证已建立：

```bash
sidraviactl auth status SESSION_ID
```

主动断开并保留账号配置：

```bash
sidraviactl auth stop SESSION_ID
```

结束使用并停止独立后台：

```bash
sidraviactl daemon stop
```

## 首次使用排障

- **程序无法启动。** 核对软件包架构和本页所列运行依赖。便携版应完整解压到可写目录，并保留可执行文件旁的配套文件。
- **后台未运行。** 先检查后台状态。独立后台已停止时可手动启动；已登记 systemd 用户服务时，启动该服务。若是 GUI 管理的后台，请在 GUI 内连接或断开。以下三条命令分别用于查询、启动独立后台、启动已登记的服务，按实际情况选择。

```bash
sidraviactl daemon status
```

```bash
sidraviactl daemon start
```

```bash
sidraviactl integration service start
```

- **没有可用接口，或认证超时。** 确认已接入目标网络，检查系统是否为网卡分配了 IPv4 地址。后台运行时可用下列命令查看最近观察到的接口。手动绑定的接口和地址应与当前网络一致；若提示尚无网络观察，稍后再查。退出其他认证客户端后重试。

```bash
sidraviactl network interfaces
```

- **账号或密码被拒绝。** 核对机构、账号及服务器提示。图形版可在连接配置中选择「更改」替换密码；核心版可在终端提示下为指定配置重新输入密码，然后重新连接。

```bash
sidraviactl config set-password CONFIGURATION_ID
```

- **密钥环锁定或不可用。** 登录保存密码的用户账户，解锁密钥环后重试。Linux 需有可用的 Secret Service；若提示凭据组件缺失，检查 `libsecret` 及程序附带的凭据助手。选择明文存储或回退至明文时，配置文件及其备份可能包含密码，请限制访问。
- **保存诊断摘要。** 保持后台运行，将 `FILE_PATH` 换成可写目录中尚不存在的文件路径。以下命令会在本机创建默认诊断摘要。反馈时附上软件版本、操作系统、操作步骤和可见错误；分享前检查文件内容，保管好账号配置及原始认证报文。

```bash
sidraviactl diagnostics export --output "FILE_PATH"
```

更多处理方法见[故障排查](troubleshooting.md)。

## 更新

以下步骤适用于兼容范围内的更新。从 `0.6.0-alpha.1` 之前的版本更换到当前版本，请按[从早期版本迁移](#从早期版本迁移)处理。

更新前请保存未完成的设置修改、备份账号配置，并阅读目标版本的发行说明。

### Windows 安装版

图形版可在设置中选择「检查更新」。如果新版支持应用内安装，确认后即可下载并安装更新；否则可前往发行页面下载。

核心版可在程序安装目录打开 PowerShell 检查更新：

```powershell
.\sidraviactl.exe update check
```

使用 MSI 升级会保留原有的组件组合与用户配置。

### Linux 系统安装版

下载新版 RPM 或 DEB，使用与首次安装相同的命令完成升级。

### 便携版

1. 下载新版软件包，完整解压至新的目录。
2. 在旧程序目录仍然可用时，[撤销已启用的系统集成](#撤销系统集成)。
3. 正常退出旧版程序，确认其后台已经停止。
4. 将旧目录中的 `config/configurations-v5.json` 复制到新版的对应位置。使用图形版时，还可以复制 `config/gui-settings.json` 以保留界面设置。
5. 启动新版，确认配置与连接状态，并按需重新设置系统集成。

保存在系统密钥环中的密码不会随配置文件一同复制。更换计算机或用户账户后，可能需要重新输入密码。

无需迁移日志或临时运行数据，不要使用旧版程序文件覆盖新版。

## 从早期版本迁移

`0.6.0-alpha.1` 是兼容性边界。此前版本均不兼容，请先备份个人数据，并确认旧版的安装方式。配置备份可供个人查询；不要直接用旧版配置或程序覆盖新版。

| 旧版形态 | 移除入口 |
|---|---|
| Windows Inno 安装版 | 从已安装应用或原卸载程序移除。若询问是否完整清除个人数据，选择“否”以保留数据。 |
| Windows Qt 安装版 | 使用该安装登记的卸载入口或随附的维护工具。 |
| Windows MSI 安装版 | 从 Windows 已安装应用中卸载对应版本。 |
| Windows 便携版 | 在原目录仍可用时撤销该副本的自启和用户 PATH，退出并停止后台，再移除目录。 |
| Fedora RPM | 从系统软件管理器移除实际安装的 GUI 或 Core 包。 |
| Debian DEB | 通过系统包管理器移除实际安装的包。 |
| Linux 便携版 | 在原目录撤销该副本的自启、命令入口及用户服务登记，退出并停止后台，再移除目录。 |

使用旧版已有的操作入口。卸载后核对残留登记的所属目录，只清理确认属于旧安装的项目。不要批量移除同名服务、用户 PATH 条目或整个 XDG 配置目录。

首次启动新版前，确认旧版程序和后台均已停止。安装版会读取[默认配置目录](privacy.md#数据保存位置)中的 `configurations-v5.json` 和 `gui-settings.json`。若有旧版留下的同名文件，将它们移至仅自己可访问的备份目录。便携版请使用新的解压目录。

安装当前版本后，重新创建配置、选择机构、输入账号和密码，确认网卡绑定并手动连接一次。系统密钥环中的密码不会随配置文件复制。按需重新设置 GUI 偏好、启动时自动登录、用户 PATH 及 systemd 用户服务。

安装、启动或更新过程中遇到问题，请参阅[故障排查](troubleshooting.md)。

## 卸载

Windows 安装版、RPM 和 DEB 卸载后均保留用户数据。

### Windows 安装版

退出 Sidravia 后，通过 Windows 的已安装应用列表卸载。

### Fedora

图形版：

```sh
sudo dnf remove sidravia
```

核心版：

```sh
sudo dnf remove sidravia-core
```

### Debian

图形版：

```sh
sudo apt remove sidravia
```

核心版：

```sh
sudo apt remove sidravia-core
```

### 便携版

撤销已启用的系统集成，正常退出程序并停止后台，然后删除程序目录。

删除便携目录会同时删除其中的配置和日志，请提前备份需要保留的内容。

### 撤销系统集成

如果便携版启用了登录自启、用户 PATH 或 systemd 用户服务，请在移动或删除程序目录前撤销相应登记。

图形版可在退出程序前，通过设置关闭登录自启和用户 PATH。

也可以在退出图形界面后，通过原目录中的命令行工具撤销登记。只需执行与实际启用的功能对应的命令。

Windows：

```powershell
.\sidraviactl.exe integration autostart disable
.\sidraviactl.exe integration path disable
```

Linux：

```sh
./sidraviactl integration autostart disable
./sidraviactl integration path disable
```

如果使用 systemd 管理后台，请先检查登记所属的安装目录：

```bash
./sidraviactl integration service status
```

确认属于当前安装后再解除登记。解除登记会同时停止该服务，但不会关闭账户级 linger 设置。

```sh
./sidraviactl integration service unregister
```

以上命令均应在原程序目录中执行。
