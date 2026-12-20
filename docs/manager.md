# 系统维护工具（MGR）

`sidraviamanager`（下文简称 **MGR**）管理当前用户的 PATH、登录自启和平台支持的系统集成。它每次执行一项操作后退出，认证会话由后台管理。

日常连接与配置使用 GUI 或 [CTL](advance.md)；普通安装版卸载从 Windows 应用列表进行。仅在需要命令行维护、排查系统集成时，使用本页命令。

本页以 Windows 命令举例。Linux 同样随包交付 MGR，管理当前用户的命令链接、登录自启和 systemd 用户服务。可先用 `sidraviamanager status` 查看当前安装能力，具体服务流程见 [Linux 便携版](linux-portable.md)。

## 调用范围与参数规则

在目标安装或便携目录打开 PowerShell，使用配套的 MGR：

```powershell
.\sidraviamanager.exe status
```

**维护目标由 MGR 自身所在目录确定，不由终端当前目录决定。** 不要将 MGR 单独复制到其他目录执行维护。

PATH 与自启任务作用于运行命令的当前 Windows 用户。正常维护无需提升权限，不支持 `--all-users`、`--force` 或指定其他账号。安装器可用 `status --directory <绝对目录>` 只读查询目标目录的集成状态，输出仍是同一 JSON 契约；写入操作始终只作用于 MGR 自身目录。

MGR 使用当前用户的串行锁协调维护。无法取得锁、确认相关进程身份或核实系统状态时，会返回失败；它不会强制终止或接管认证后台。

需要程序启动后自动认证时，在 GUI 设置中为普通模式开启自动登录并选好配置，或参阅[命令行的自动连接参数](advance.md#保存配置)。

## 完整命令表

下表列出常用命令路径。完整平台能力请查询本机版本及 `status` 结果。查看帮助可单独运行：

```powershell
.\sidraviamanager.exe --help
```

无参数、`help` 和 `-h` 也可显示帮助。**MGR 不支持在具体操作后追加 `--help`**，例如 `path enable --help` 会被视为参数无效。

| 命令 | 作用 | 写入或限制 |
| --- | --- | --- |
| `status` | 查询本目录的用户 PATH、自启状态和 GUI 文件可用性 | 不修改 PATH、计划任务、认证配置或会话 |
| `path enable` | 将 MGR 所在目录加入当前用户 PATH | 已存在时不重复添加，写后重新核对 |
| `path disable` | 从当前用户 PATH 移除匹配本目录的条目 | 保留其他目录，不卸载程序 |
| `autostart set gui` | 下次登录时启动本目录 GUI | 需要同目录 `Sidravia.exe`；不立即启动 GUI |
| `autostart set daemon` | 下次登录 Windows 时启动本目录独立后台 | 需要同目录 `sidraviactl.exe`；设置时不立即启动，后台启动后是否认证取决于自动登录配置 |
| `autostart disable` | 删除已确认归属于本目录和当前用户的自启任务 | 不停止当前程序；不存在任务也可成功 |
| `status --layout` | 查询当前安装布局 | 只读 |
| `cleanup status` | 预览安装版数据清理范围 | 只读，结果包含本次确认值 |
| `cleanup apply --confirm TOKEN` | 按预览范围清理当前用户安装版数据 | 需要准确的确认值，操作不可撤销 |
| Linux `service <动作>` | 管理 systemd 用户服务 | 见[服务操作](linux-portable.md#systemd-用户服务) |
| Linux 系统包 `update check` | 检查适用的发行版 | 由包管理器安装新版 |


MGR 不提供安装、升级、修复或删除程序文件的命令，这些工作由安装器承担。CTL 的 `integration` 和 GUI 共用这些管理能力。Linux 的服务入口可用 `sidraviamanager service <动作>` 或 `sidraviactl integration service <动作>`。

## 查询、PATH 与自启

按需要分别执行，不要把启用和禁用示例当作一段批处理：

```powershell
.\sidraviamanager.exe status
.\sidraviamanager.exe path enable
.\sidraviamanager.exe path disable
```

PATH 写入保留其他条目和原有字符串类型，目录匹配忽略大小写和末尾路径分隔符；维护时请使用完整路径。写后会校验并广播环境变更，现有终端不会自动刷新其环境，请打开新终端。

自启模式二选一：

```powershell
.\sidraviamanager.exe autostart set gui
```

或：

```powershell
.\sidraviamanager.exe autostart set daemon
```

关闭自启：

```powershell
.\sidraviamanager.exe autostart disable
```

MGR 管理计划任务根目录中的 `SidraviaDaemon`，按当前用户登录触发、使用普通用户权限。GUI 模式执行 `Sidravia.exe`，窗口可见性按 GUI 的启动偏好决定。旧的托盘启动任务仍可识别，重新选择 GUI 自启会按当前方式登记。后台模式执行 `sidraviactl.exe daemon start --log-level debug`。普通后台依据当前自动登录策略决定启动后是否认证。

已有同名任务若无法确认属于当前用户、本目录及预期动作，会显示 `conflict`。查询 `status` 会返回这一冲突状态。MGR 会拒绝修改有冲突的任务，MSI 卸载会保留该任务。不要靠覆盖或删除未知任务来消除提示。移动便携目录前，应从旧目录正常撤销自启和 PATH，移动后再从新目录设置。

## 安装与卸载

用户安装版 MSI 负责程序文件的安装、更新和卸载。首次安装可配置自启、PATH 和快捷方式，步骤见[快速开始](quick-start.md#windows)。日常更新保留自启和 PATH 设置。最终卸载尝试清理该安装拥有的登录任务及 PATH，保留其他应用的登记。单独删除本机数据前，先按[备份与卸载](privacy.md#备份与卸载)确认范围。若卸载后仍启动旧版，请核对任务计划里的执行路径和账户，以及 PATH 指向的旧目录。

### 系统服务维护

Windows x86_64 和 ARM64 的系统安装版默认使用应用管理。安装向导可将安装目录加入系统 PATH，当前用户的登录任务仍由 MGR 管理。用户安装版和便携版不能直接登记系统服务。

需要系统服务时，先关闭登录自启，再按[图形界面指南](guide.md#windows-系统安装版)操作。仅安装核心时，停止应用后台后，在系统安装目录的 PowerShell 中运行以下命令，核对本地管理员账户并确认。首次启用将创建手动启动的服务。日常启停无需提权。

```powershell
.\sidraviamanager.exe service operator grant --interactive
```

要让后台在无人登录时随 Windows 启动，在设置中停止后台，打开「开机自动启动后台」。由登记管理员本人确认 Windows 提权提示，再核对账户和服务程序。取消确认会保留原设置。切换启动方式后服务仍保持停止，如需立即使用请手动启动。

也可以在系统安装版的程序目录中打开普通 PowerShell 窗口。以下命令分别用于开启和关闭开机自动启动，按需要选用一条。

```powershell
.\sidraviamanager.exe service operator automatic --interactive
.\sidraviamanager.exe service operator manual --interactive
```

撤销管理权限会保留该管理员的服务配置和凭据。同一 Windows 账户重新授权后，可继续使用原配置和自动登录设置。首次授权的其他账户从空白配置开始。详见[服务数据位置](privacy.md#windows)。

要切回应用管理，先停止服务，关闭「开机自动启动后台」，再选择「切回应用管理」。也可以在服务处于手动且已停止时运行以下命令。确认后将移除服务登记和管理授权，保留服务账户的数据。若要卸载，请退出界面并停止应用后台。

```powershell
.\sidraviamanager.exe service operator revoke --interactive
```

## JSON 输出与退出码

下文为系统集成结果。清理和更新子命令也输出 JSON，但各自拥有独立的字段。系统集成向 stdout 输出一个 UTF-8 JSON 对象，当前版本为 `1`。不输出原始内部错误原因。退出码：`0` 操作成功、`1` 操作或输出失败、`2` 参数无效。没有 JSON 或 JSON 不完整时应视为结果无法确认，不把它当作成功。

| 字段 | 类型 | 含义 |
| --- | --- | --- |
| `version` | 整数 | 结果结构版本，当前 `1` |
| `ok` | 布尔值 | 本次操作是否确认成功 |
| `code` | 字符串 | 稳定结果码，成功通常为 `ok` |
| `capabilities` | 字符串数组 | 当前平台公布的能力，如 `user_path`、`user_autostart` |
| `directory` | 字符串，可省略 | 本次维护目录 |
| `pathEnabled` | 布尔值 | 本次 PATH 查询或操作观察的结果 |
| `changed` | 布尔值 | 成功时本次操作是否发生修改；失败时不能据此判定未修改 |
| `warning` | 字符串，可省略 | 已成功操作的附加提醒，如环境广播失败 |
| `autostart` | 字符串，可省略 | `disabled`、`gui`、`daemon`、`conflict` |
| `guiAvailable` | 布尔值 | 同目录存在常规 GUI 文件；不证明 GUI 可启动或运行验收通过 |

每项操作只返回相关状态。需要同时查询 PATH、自启和 GUI 文件时，运行 `status`。`capabilities` 列出平台支持的能力，操作结果看 `ok` 和 `code`。

PowerShell 脚本应先保存退出码，再解析并核对 JSON；缺失、格式错误或不支持的结构版本均应报错：

```powershell
$managerOutput = & .\sidraviamanager.exe status
$managerExit = $LASTEXITCODE
try {
    $managerResult = $managerOutput | ConvertFrom-Json -ErrorAction Stop
} catch {
    throw '维护工具未返回有效 JSON，操作结果无法确认'
}
if ($null -eq $managerResult -or $managerExit -ne 0 -or $managerResult.version -ne 1 -or -not $managerResult.ok) {
    throw '无法确认 Sidravia 系统集成状态'
}
if ($managerResult.autostart -eq 'conflict') {
    throw '存在自启任务冲突，请先核对任务归属'
}
$managerResult
```

CTL `integration ...` 也输出相同的公开结果字段，但其失败退出码统一为 `1`，包括 CTL 参数错误；不要套用 MGR 的参数错误退出码 `2`。

## 结果码与处理

| 结果码 | 含义和处理 |
| --- | --- |
| `ok` | 本次操作已确认成功；仍需检查 `warning` 和具体状态 |
| `invalid_arguments` | 命令、参数数量或参数组合无效；MGR 没有通用附加选项 |
| `executable_path_failed` | 无法确定 MGR 自身的绝对路径 |
| `unsupported` | 当前平台未实现系统集成 |
| `integration_process_boundary_failed` | 无法建立维护进程及其子进程的生命周期边界 |
| `integration_lock_failed` | 无法取得当前用户的维护锁，或等待超时 |
| `invalid_directory` | 目录无法安全表示为 PATH 条目 |
| `path_read_failed` | 无法读取用户 PATH |
| `path_write_failed` | PATH 写入失败，可能已部分改变；重新查询 |
| `path_verify_failed` | 写后校验失败或遇到并发变化；核对现值，不覆盖其他程序的后续修改 |
| `scheduled_task_query_failed` | 无法查询自启计划任务 |
| `scheduled_task_conflict` | 同名任务归属、动作或用户等不匹配；保留未知任务并核实 |
| `scheduled_task_verify_failed` | 自启操作后校验失败；查询实际状态 |
| `scheduled_task_operation_failed` | 计划任务操作或受控 PowerShell 调用失败 |
| `scheduled_task_response_invalid` | 平台任务返回值无效，不能确认成功 |
| `unsupported_release_script_host` | 任务管理要求系统 Windows PowerShell 5.1 Desktop；安装 PowerShell 7 不替代此依赖 |
| `autostart_target_missing` | 同目录缺少选定自启目标程序 |
| `integration_failed` | 其他维护失败的兜底分类，不泄露原始内部原因 |

`warning: environment_notification_failed` 表示 PATH 写入及校验已成功，但环境变更广播失败；先打开新终端核对，不必把它当成写入失败重复修改。超时、输出中断或其他失败均不保证没有副作用，先读取实际状态再决定是否重试。

## 实现与验收边界

入口见 [MGR 命令解析](../cmd/sidraviamanager/main.go)、[结果结构与 PATH](../internal/installation/shellintegration/path.go)、[Windows 操作分派](../internal/installation/shellintegration/platform_windows.go)、[计划任务规则](../internal/installation/shellintegration/task.ps1)、[MSI 安装与卸载集成](../packaging/windows/msi)。

返回：[CTL 高级使用](advance.md) · [使用指南](guide.md) · [数据与隐私](privacy.md)
