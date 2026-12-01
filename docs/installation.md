# 安装、更新与卸载

## 下载

从 [GitHub Releases](https://github.com/CaelestisAstesia/sidravia/releases) 下载适用于你的系统和处理器架构的软件包。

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

Windows 用户可在 PowerShell 中执行：

```powershell
Get-FileHash ".\实际下载的文件名" -Algorithm SHA256
```

Linux 用户可在终端中执行：

```sh
sha256sum "实际下载的文件名"
```

将命令输出的 SHA-256 摘要与校验清单中的对应记录比较。若不一致，请重新下载。

## Windows

Windows 图形版已包含所需的 Visual C++ 运行库，无需另行安装。

在应用内查看学校公告需要 [Microsoft Edge WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/)，不影响网络认证功能的使用。

### 安装版

打开下载的 MSI 安装包，按安装向导完成安装。Sidravia 安装在当前用户账户下，通常无需管理员权限。

默认安装图形界面和核心组件，也可以选择仅安装核心组件。

未经过 Windows 代码签名的安装包可能触发系统安全提示。请确认软件包来自项目的发行页面，并核对下载文件的校验值。

安装完成后，可从开始菜单打开 Sidravia。仅安装核心组件时，可在程序安装目录中通过 PowerShell 使用 `.\sidraviactl.exe`。

### 便携版

将 ZIP 文件完整解压至当前用户可写的目录。

- 图形版：运行 `Sidravia.exe`。
- 核心版：在解压后的目录中使用 `.\sidraviactl.exe`。

请保留随包文件与目录，不要单独移动可执行文件或直接在压缩包内运行程序。

便携版的配置和日志主要保存在程序目录内，与安装版分别管理。

## Linux

### Fedora

选择与系统架构匹配的 RPM：

- `sidravia`：图形版。
- `sidravia-core`：核心版。

在下载目录中执行：

```sh
sudo dnf install "./实际下载的文件名.rpm"
```

依赖由 DNF 安装。

图形版可从应用菜单启动，命令行工具可直接通过 `sidraviactl` 使用。

### Debian

选择与系统架构匹配的 DEB：

- `sidravia`：图形版。
- `sidravia-core`：核心版。

在下载目录中执行：

```sh
sudo apt install "./实际下载的文件名.deb"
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
tar -xf "实际下载的文件名.tar.xz"
```

上述命令同样适用于 `.tar.gz` 文件。

进入解压后的程序目录，启动图形界面：

```sh
./sidravia_gui
```

核心版可在同一目录使用 `./sidraviactl`。

请使用普通用户账户运行 Sidravia，无需以 root 身份启动。

安装完成后，请参阅[图形界面使用手册](guide.md#第一次连接)进行首次配置与认证。

## 更新

更新前请保存未完成的设置修改。跨版本升级时，建议备份账号配置并阅读新版发行说明。

### Windows 安装版

图形版可在设置中选择「检查更新」。如果新版支持应用内安装，确认后即可下载并安装更新；否则可前往发行页面下载。

核心版可通过 `sidraviactl update check` 检查更新。未加入 PATH 时，请在程序安装目录中使用 `.\sidraviactl.exe`。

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

### 从旧版 Windows 安装程序迁移

从早期非 MSI 安装版迁移时，请先通过原卸载程序移除旧版，并保留需要的用户数据，再安装新版 MSI。

旧版与新版的数据格式可能不同，请保留备份，并准备在新版中重新配置账号。

安装、启动或更新过程中遇到问题，请参阅[故障排查](troubleshooting.md)。

## 卸载

Windows 安装版、RPM 和 DEB 默认保留当前用户的配置和凭据。

### Windows 安装版

退出 Sidravia 后，通过 Windows 的已安装应用列表卸载。

完整 MSI 卸载界面提供默认关闭的本机数据清理选项。系统入口只显示基本界面时，可用原安装包运行 `msiexec /x "Sidravia 安装包.msi" /qf`，也可在卸载前从应用内清理。勾选后，清理回执写入 `%LOCALAPPDATA%\Sidravia-uninstall`，其中包含本次执行时间及清理结果。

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

### 清理安装版的本机数据

图形版可在设置中打开「清理本机数据」。核心版在当前账号下执行以下命令，先确认输出的类别，再将本次输出中的 `confirmation` 值传给第二条命令。

```sh
sidraviactl cleanup status
sidraviactl cleanup apply --confirm <confirmation>
```

清理会停止当前安装的后台，移除保存的连接配置、关联凭据、界面设置、应用日志和能确认归属的更新缓存。若返回凭据待清理，请解锁系统密钥环后重新预览并重试。Linux 可在清理完成后通过包管理器卸载。Debian 的 `apt purge` 处理包级数据，个人数据使用上述入口清理。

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

如果使用 systemd 管理后台，请先通过 `./sidraviactl integration service status` 确认用户服务登记属于当前安装。解除登记会同时停止该服务，但不会关闭账户级 linger 设置。

```sh
./sidraviactl integration service unregister
```

以上命令均应在原程序目录中执行。
