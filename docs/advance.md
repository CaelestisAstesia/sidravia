# 命令行高级使用

`sidraviactl`（下文简称 **CTL**）提供一次性认证、保存配置、多配置管理、独立后台、网卡查询与诊断导出等功能。日常使用 GUI 连接网络，可直接阅读[快速开始](quick-start.md)和[使用指南](guide.md)。

版本变化见[变更日志](../CHANGELOG.md)。预发布版本可能调整命令和参数，使用其他版本时，请同时核对对应发行说明及命令的 `--help`。

Windows 示例使用 PowerShell，假定当前目录为完整解压或安装后的程序目录，以 `.\sidraviactl.exe` 运行。已加入用户 PATH 时，可直接输入 `sidraviactl`。Linux 便携包使用 `./sidraviactl`，RPM 和 DEB 安装后可直接使用 `sidraviactl`。Linux GUI 的自启和 PATH 设置见[便携版说明](linux-portable.md)，Linux 使用 `integration service` 管理 systemd 用户服务。PATH 和桌面自启的 CTL 命令仅供 Windows 使用。

`CONFIGURATION_ID`、`SESSION_ID`、`USER`、`NEW_USER`、`INTERFACE_ID` 和 `LOCAL_IPV4` 是示例中的占位值。分别换成实际配置 ID、会话 ID、登录账号、修改后的账号、网卡 ID、本地 IPv4 地址。交互式输入密码时不会回显；不要把密码直接写进命令行参数。

[后台与命令副作用](#后台与命令副作用) · [认证参数](#认证启动参数) · [配置参数](#更新密码与删除参数) · [MGR 完整参考](manager.md) · [协议覆写](override.md)

## 与 GUI 配合使用

Sidravia 支持以下认证后台模式。

| 模式 | 使用方 | 生命周期 |
| --- | --- | --- |
| `desktop` | GUI | 由 GUI 启动和管理；隐藏到托盘后继续运行，真正退出 GUI 后结束 |
| `headless` | CTL | 独立运行；单条 CTL 命令执行结束后，后台及认证可以继续运行 |
| `systemd` | Linux GUI 与 CTL | 由用户服务管理器托管，退出 GUI 后后台与认证继续运行 |

普通独立后台可供同一安装的 GUI 和 CTL 使用。打开 GUI 会连接既有后台；退出 GUI 不会停止它。对由 GUI 启动的后台，配套 CTL 也可以查看配置、会话、网络和诊断，并通过普通配置及认证命令操作同一份状态。后台启停仍由启动方负责，系统托管后台用 `integration service` 管理。退出 GUI 可能结束它拥有的后台，旧 Session ID 随后台结束而失效。

多会话后台仅由 CTL 管理。GUI 即使在会话为空时也会提示使用 CTL。需要改回 GUI 时，请先显式停止该后台，再打开 GUI。

GUI 和 CTL 编辑的是同一份持久协议上报覆写。修改或清除方式见[协议上报覆写](override.md)。

## 独立后台

启动并查询后台：

```powershell
.\sidraviactl.exe daemon start
.\sidraviactl.exe daemon status
```

`daemon status` 查询后台运行状态。已有保存配置开启自动登录时，启动后台可能自动发起认证。手动连接前，先查看当前会话：

```powershell
.\sidraviactl.exe auth list
```

停止后台会结束相关认证会话：

```powershell
.\sidraviactl.exe daemon stop
```

需要重启时执行：

```powershell
.\sidraviactl.exe daemon restart
```

普通后台重启会中断当前连接，使旧 Session ID 失效。保存的普通模式自动登录策略可能随后发起认证，临时认证仍需手动重开。多会话后台不接受 `daemon restart`，请先 `daemon stop`，再按下节显式启动。

## 多会话与组合清单

多会话只用于 CTL 独立后台。启动后即使已有自动登录配置也会保持空闲，需显式指定要启动的配置或会话。每路须同时绑定实际网卡 ID 与本地 IPv4；`network interfaces` 可查看候选。已绑定的网卡或地址暂不可用时会等待原目标恢复。报文中的协议覆写值不能替代实际绑定。

下面以 `campus-wired` 和 `campus-lab` 代表两份已有配置的 ID。先用 `config list` 核对实际 ID，并用[指定网卡的步骤](#指定网卡)保存各自的绑定。在工作目录创建 UTF-8 文本 `campus-sessions.json`，清单只允许一个非空的 `configurations` 数组，ID 不可重复。清单不保存凭据，也无需放在程序目录；相对路径按终端的当前目录解释。

```json
{
  "configurations": ["campus-wired", "campus-lab"]
}
```

在清单所在目录打开 PowerShell，并确保配套的 CTL 在 PATH 中。也可将命令名替换为完整的可执行文件路径。

```powershell
sidraviactl daemon start --multi-session
sidraviactl compose up --file .\campus-sessions.json
sidraviactl auth list
```

如果尚无后台，`compose up` 可以直接启动多会话后台；如果普通后台正在运行或登记了 systemd 托管，则先处理模式冲突。也可以用 `auth start --config ID` 单独拉起某份配置。

在同一目录执行以下命令，停止清单内的全部会话，包括此前单独启动的对应配置；清单外会话继续运行。无后台时 `down` 不会启动后台，确认为已停止时返回成功。

```powershell
sidraviactl compose down --file .\campus-sessions.json
```

进入逐项处理后，标准输出是一个 JSON 对象，含按清单顺序的 `results` 以及 `succeeded`、`failed` 数量。某项请求失败时其他成员仍可继续，整体退出码为非零。清单无效或启动时遇到模式冲突等错误可能在生成报告之前返回；脚本应同时检查退出码及报告是否完整。收到启动回执后用 `auth list` 或 `auth watch` 确认认证状态。遇到 `explicit_binding_required`，检查该配置是否显式绑定；遇到 `local_endpoint_in_use`，检查网卡地址和本地端口是否为其他会话所用。

## 查询文件位置

```sh
sidraviactl paths
sidraviactl paths logs
sidraviactl paths --all --json
```

查询按当前安装布局和命名空间解析路径，不会启动后台或创建目录。`--all` 包含运行记录和旧版兼容位置。指定名称时只返回该项的路径。`--json` 输出对象列表，指定名称时输出单个对象。字段 `key`、`path`、`directory` 和 `protected` 分别表示名称、绝对路径、是否为目录和是否受保护。

## 后台与命令副作用

| 命令 | 后台不存在时 | 主要行为与影响 |
| --- | --- | --- |
| `daemon status` | 查询，不启动 | 可跨模式查询；执行成功不表示后台在线或认证成功 |
| `daemon start [--multi-session] [--log-level LEVEL]` | 启动独立后台 | 复用同模式兼容后台；普通模式可能触发自动登录，多会话等待显式启动 |
| `daemon stop` | 已停止也可成功 | 停止独立后台及其认证会话 |
| `daemon restart [--log-level LEVEL]` | 启动独立后台 | 中断已有连接，旧 Session ID 失效；可能重新触发自动登录 |
| `profile list`、`auth list/status/watch`、`config list/show`、`network interfaces` | 报告无法连接，不启动 | 查询已有独立后台或 systemd 用户服务 |
| `compose up/down --file PATH` | `up` 可启动多会话后台；`down` 不启动 | 逐项启动或停止清单成员 |
| `diagnostics export` | 报告无法连接，不启动 | 导出诊断到新文件，不覆盖已有文件；不支持 `--probe` |
| `auth start/stop/restart/remove`、`config create/update/set-password/remove` | 可按需启动独立后台 | 改变会话或配置；操作失败时，后台启动或自动登录仍可能已经发生 |
| `integration status/path/autostart` | 不依赖认证后台 | 通过 MGR 管理 Windows 当前用户系统集成 |
| `integration service ...` | 按操作查询、启动或停止服务 | 在 Linux 管理已登记的 [systemd 用户服务](linux-portable.md#systemd-用户服务) |
| `help`、公开命令的 `--help` / `-h` | 不启动 | 显示帮助 |

配套的认证、配置及只读查询可连接 `desktop`、`headless` 或 Linux `systemd` 后台。需要启停托管后台时，用 `integration service start`、`stop` 或 `restart`。CTL 与后台必须来自同一构建的配套程序。

命令失败不一定意味着没有发生任何操作。遇到启动或执行结果未确认的提示时，请先查询后台、会话或配置状态，再决定是否重试。

## 一次性认证

确认独立后台已启动，并通过 `auth list` 检查是否已有自动登录或其他认证会话，再列出机构配置并发起认证：

```powershell
.\sidraviactl.exe profile list
.\sidraviactl.exe auth start --profile jlu-521d --username 'USER'
```

将 `USER` 替换为实际账号。程序随后交互式读取密码，输入不会回显。`jlu-521d` 是吉林大学的机构 Profile ID，其他机构应使用 `profile list` 中实际提供的 ID。

本次认证不会创建持久保存的账号配置，但会在当前后台保留会话记录。示例未指定网卡与 IPv4，采用自动选择，通常建议保留此方式。

发起认证后，使用返回的 Session ID 查询结果，或持续观察：

```powershell
.\sidraviactl.exe auth list
.\sidraviactl.exe auth status SESSION_ID
.\sidraviactl.exe auth watch
```

`auth watch` 显示当前状态并持续观察合并后的更新。通信中断后，终端会提示最后显示的状态可能已过期，并尝试重新连接已有后台。重连成功后会显示新连接的当前状态。按 Ctrl+C 退出观察，已有认证会继续运行。

按需管理已有会话：

```powershell
.\sidraviactl.exe auth stop SESSION_ID
.\sidraviactl.exe auth restart SESSION_ID
.\sidraviactl.exe auth remove SESSION_ID
```

- `stop`：停止认证，保留会话记录。
- `restart`：重新发起认证，可能中断当前连接。
- `remove`：停止认证并移除会话记录。

上述操作不会删除持久保存的账号配置；后台结束后，一次性会话的 Session ID 不再有效。

## 认证启动参数

`auth start` 支持三种互斥形式，每次只能选择一种：

```text
sidraviactl auth start --profile PROFILE --username USER [--password-stdin] [--interface-id ID --local-ipv4 IPv4]
sidraviactl auth start --config CONFIGURATION_ID
sidraviactl auth start --session SESSION_ID
```

| 参数 | 作用与限制 |
| --- | --- |
| `--profile PROFILE`、`--username USER` | 使用指定机构和账号发起一次性认证，不创建保存配置 |
| `--password-stdin` | 从标准输入读取一行密码；仅用于一次性认证，省略时交互式读取 |
| `--interface-id ID`、`--local-ipv4 IPv4` | 一次性认证的实际网卡绑定，必须成对提供；普通模式省略时自动选择，多会话必填 |
| `--config CONFIGURATION_ID` | 使用保存的账号、绑定和覆写，启动或确保对应会话运行 |
| `--session SESSION_ID` | 确保当前后台保留的会话运行；不会强制重启正在认证、已连接、等待或错误状态的会话 |

`--config` 与 `--session` 不能混用，也不能附加一次性认证的账号、密码或网卡参数。需要修改保存配置时，应使用 `config` 命令。

一次性认证不提供 `--auto-login`、`--auto-reconnect` 或 `--automatic-binding` 参数。普通模式通常可省略绑定参数。多会话模式的每次认证都须指定真实绑定，见[指定网卡](#指定网卡)。

参数名后的 `PROFILE`、`USER`、`CONFIGURATION_ID`、`SESSION_ID` 等都是待替换值，使用空格与参数名分隔。

`auth start --session ID` 可恢复已停止且仍被后台保留的会话；需要明确重新尝试失败或等待中的认证时，使用 `auth restart ID`。认证结果通过 `auth status ID` 或 `auth watch` 查看。

## 保存配置

交互式创建配置，按提示填写机构、账号、密码和连接偏好：

```powershell
.\sidraviactl.exe config create
```

查看已保存配置：

```powershell
.\sidraviactl.exe config list
.\sidraviactl.exe config show CONFIGURATION_ID
```

`config list` 和 `config show` 显示公开配置信息，不回显密码。需要认证时，使用配置 ID 启动：

```powershell
.\sidraviactl.exe auth start --config CONFIGURATION_ID
```

创建配置本身不会立即发起该配置的认证。不过，配置命令可能按需启动后台，已有配置的自动登录仍可能发生，详见[后台与命令副作用](#后台与命令副作用)。

- **Configuration ID**：持久保存的配置标识，程序重启后仍存在，不能通过 `config update` 修改。
- **Session ID**：当前后台中的认证会话标识，后台结束后失效，不能替代 Configuration ID。
- 普通模式最多一路活动认证；多会话模式允许同时启动不同配置，每份配置至多对应一路会话。

按需修改自动连接偏好或密码：

```powershell
.\sidraviactl.exe config update CONFIGURATION_ID --auto-login true
.\sidraviactl.exe config update CONFIGURATION_ID --auto-reconnect true
.\sidraviactl.exe config set-password CONFIGURATION_ID
```

`config update` 的 `--auto-login` 和 `--auto-reconnect` 必须明确提供 `true` 或 `false`。这些参数修改单份配置的标志。GUI 通过设置保存普通模式的全局选择、自动登录及自动重连策略。已有全局策略时，`--auto-login` 不会替换它；多会话从不按配置自动启动，但显式启动的会话可按各配置的重连设置恢复。

**修改认证输入可能结束旧会话。** 账号、机构、网卡绑定或协议覆写实际变化后，旧会话会退役，需要重新连接；调用 `set-password` 即使输入相同密码，也会清理旧会话。仅修改显示名称或自动连接偏好，不会立即替换当前会话。

便携版 `config create` 默认保存明文密码，`config set-password` 默认沿用原保存方式。普通安装版默认使用系统密钥环。可指定 `--password-storage keyring` 或 `--password-storage plaintext`，Windows 系统服务只支持密钥环。保存与备份前请了解[数据与隐私](privacy.md#账号与密码)。

## 创建参数、脚本与多配置

以下示例创建 ID 为 `daily` 的配置，指定机构、账号、显示名称和自动连接偏好；密码仍通过隐藏提示输入。`daily` 是示例配置 ID，后续命令应替换为实际 ID。

```powershell
.\sidraviactl.exe config create --id daily --profile jlu-521d --username 'USER' --name '日常连接' --auto-login=false --auto-reconnect=true
```

| 创建参数 | 说明 |
| --- | --- |
| `--id ID` | 自定义配置 ID；非交互创建必填 |
| `--profile ID` | 内置机构 Profile ID；非交互创建必填，吉林大学为 `jlu-521d` |
| `--username USER` | 认证账号；非交互创建必填 |
| `--name NAME` | 可选显示名称 |
| `--password-stdin` | 从标准输入读取密码，供非交互调用 |
| `--auto-login[=true\|false]` | 非交互创建省略时为 `false`；交互创建未指定时会询问 |
| `--auto-reconnect[=true\|false]` | 非交互创建省略时为 `true`；交互创建未指定时会询问 |
| `--interface-id ID` 与 `--local-ipv4 IPv4` | 必须成对使用，指定实际网络绑定；未提供时可自动选择 |
| `--protocol-override-file PATH` | 保存[协议上报覆写](override.md) |
| `--allow-insecure-storage` | 明确允许在存储保护不足时继续；**不会加密或修复文件权限** |

**交互创建**：未提供的配置 ID、机构、账号和自动连接偏好会通过提示补充；未提供绑定参数时，会询问网卡选择，通常建议选择自动绑定。创建命令不提供 `--automatic-binding` 或 `--clear-protocol-override`。

**脚本创建**：完全非交互调用必须提供 `--id`、`--profile`、`--username` 和 `--password-stdin`。省略绑定参数时自动选择网卡；建议显式指定自动登录和自动重连偏好，让脚本行为清楚可见。

自动化程序应通过标准输入传入一行 UTF-8 密码，不要将密码直接写入命令行参数、终端历史或公开脚本。Windows PowerShell 5.1 的默认管道编码可能改变非 ASCII 字符，使用时应确认传入编码。

**输入限制**：标准输入密码上限为 4096 字节，末尾的 LF 或 CRLF 会被移除。账号和密码还需符合协议限制。Dr.COM 账号按严格 GBK 编码后最多 36 字节；账号、密码及主机文本不接受 NUL 或 GBK 无法表示的字符。长度按编码后的字节计算。

## 更新密码与删除参数

常用更新示例：

```powershell
.\sidraviactl.exe config update daily --name '宿舍连接' --username 'NEW_USER'
.\sidraviactl.exe config update daily --auto-login true --auto-reconnect false
.\sidraviactl.exe config set-password daily
```

完整语法：

```text
sidraviactl config update ID [--name NAME] [--profile PROFILE] [--username USER] [--auto-login true|false] [--auto-reconnect true|false] [--interface-id ID --local-ipv4 IPv4 | --automatic-binding] [--protocol-override-file PATH | --clear-protocol-override] [--allow-insecure-storage]
sidraviactl config set-password ID [--password-stdin] [--allow-insecure-storage]
sidraviactl config remove ID [--yes] [--allow-insecure-storage]
```

| 更新参数 | 作用与限制 |
| --- | --- |
| `--name NAME` | 修改显示名称；`--name=` 清除名称，避免旧版 PowerShell 丢弃空字符串参数 |
| `--profile PROFILE` | 修改机构 Profile；吉林大学使用 `jlu-521d`，兼容版使用 `jlu-compat-520d`，可先用 `profile list` 查询 |
| `--username USER` | 修改认证账号；密码通过 `set-password` 单独修改 |
| `--auto-login true\|false` | 必须明确提供值；开启不会立即连接，且只能有一份配置开启自动登录 |
| `--auto-reconnect true\|false` | 必须明确提供值；下次连接生效 |
| `--interface-id ID`、`--local-ipv4 IPv4` | 成对设置真实绑定，与 `--automatic-binding` 互斥 |
| `--automatic-binding` | 恢复自动选择。未明确绑定的配置可保存，普通模式可正常使用，多会话拒绝启动 |
| `--protocol-override-file PATH` | 整体替换覆写，与 `--clear-protocol-override` 互斥 |
| `--clear-protocol-override` | 清除覆写，不接受 `=false` |
| `--allow-insecure-storage` | 在存储保护不足时明确同意操作，不修复权限、不启用加密 |

**省略字段**：未指定的字段保持原值，密码通过 `set-password` 单独修改，配置 ID 不可更改。单独运行 `config update ID` 只会进入显示名称修改，不是所有字段的逐项向导；空输入表示保留，`-` 表示清除，没有实际更新项时会报错。脚本更新必须明确提供至少一个更新项。

**修改密码**：`config set-password ID` 交互式读取新密码；非交互调用必须使用 `--password-stdin`。改密码会清理关联旧会话，即使输入与原来相同的密码，也需要按需重新连接。

**删除配置**：`config remove ID` 会要求确认，删除持久配置及其中的账号密码，并结束关联会话。脚本使用 `--yes` 明确确认删除。命令会在开始时读取配置版本，期间若配置被其他入口修改，删除会失败，可重新检查配置后再执行。只移除运行会话可使用 `auth remove ID`。

```powershell
.\sidraviactl.exe config remove daily
```

**存储保护与操作结果**：创建、更新、改密码和删除均支持 `--allow-insecure-storage`，该选项不会加密密码或修复权限，删除确认的 `--yes` 也不能替代存储保护同意。不要遇到错误就自动追加这些选项。

输入校验失败不会替换配置，但保存后的会话清理失败、通信中断或输出失败，可能发生在修改已生效之后。遇到结果未确认时，先用 `config show ID` 和 `auth list` 核对，再决定是否重试；不要仅凭非零退出码判断「未保存」。

## 指定网卡

**通常建议保留自动选择网卡。** 网络自持机制依赖自动选择来处理接口变化；仅在自动选择未选中认证网络，或明确需要固定接口时，使用手动绑定。

在已有独立后台中，查询当前观察到的网卡与 IPv4：

```powershell
.\sidraviactl.exe network interfaces
```

从输出中选择同一接口下当前可绑定的接口 ID 和 IPv4；也可以参考输出提供的 PowerShell 绑定参数。列表是已观察到的状态，实际使用时仍会重新检查绑定是否可用。

```powershell
.\sidraviactl.exe config update CONFIGURATION_ID --interface-id 'INTERFACE_ID' --local-ipv4 'LOCAL_IPV4'
```

绑定实际发生变化后，关联旧会话会退役，需要按需重新连接。恢复自动选择：

```powershell
.\sidraviactl.exe config update CONFIGURATION_ID --automatic-binding
```

一次性认证也支持成对提供 `--interface-id` 与 `--local-ipv4`。普通模式省略时自动选择；多会话模式必须明确指定绑定。

**手动绑定不可用时，程序会等待其恢复，不会自动切换到其他网卡或地址。** 更换网络或 IPv4 后，请更新绑定或恢复自动选择。

协议上报 IPv4 覆写只改变认证报文中的字段，不改变实际网卡或 socket 源地址。

## 诊断与日志

以下查询和导出要求已有独立后台，不会自动启动后台。

**诊断导出**：将诊断摘要写入新文件：

```powershell
.\sidraviactl.exe diagnostics export --output .\sidravia-diagnostics.json
```

`--output PATH` 必填，父目录必须已存在，目标文件必须尚不存在。导出不覆盖已有文件，也不支持 `--probe`。

导出摘要不含密码或原始认证报文，分享前仍应检查网络和环境信息。写入失败可能留下不完整文件；完成提示输出失败时，文件也可能已经完整写入。请先检查实际文件，重新导出时使用尚不存在的路径。

**日志等级**：独立后台支持 `info`、`debug`、`trace`，默认使用 `debug`。启动时可指定：

```powershell
.\sidraviactl.exe daemon start --log-level debug
```

已有兼容后台时，`daemon start` 会复用它，不会热更新日志等级。需要更改运行中后台的等级时，显式重启：

```powershell
.\sidraviactl.exe daemon restart --log-level info
```

重启会中断当前连接，使旧 Session ID 失效。`trace` 可能记录完整认证报文，仅在排障需要时开启；结束后恢复原日志等级并重启后台。降低等级不会删除已有 TRACE 日志，分享前请阅读[数据与隐私](privacy.md#日志与诊断)。

## Windows 自启与 PATH

Windows 和 Linux 包包含独立的 `sidraviamanager`。CTL 的 `integration` 调用同一维护能力，查询自启或命令入口时不要求认证后台已启动。请使用完整程序包中的配套工具。

**查询状态：**

```powershell
.\sidraviactl.exe integration status
```

**用户 PATH**：按需选择启用或撤销，不必依次执行：

```powershell
.\sidraviactl.exe integration path enable
.\sidraviactl.exe integration path disable
```

启用后，新打开的终端可以直接使用命令；已有终端不会自动更新环境，请重新打开。

**开机自启**：按需选择一种模式，或关闭自启：

```powershell
.\sidraviactl.exe integration autostart set gui
.\sidraviactl.exe integration autostart set daemon
.\sidraviactl.exe integration autostart disable
```

- `set gui`：下次登录 Windows 时启动图形界面和后台，需要同目录包含 GUI 组件。是否隐藏主窗口沿用 GUI 设置。
- `set daemon`：下次登录 Windows 时仅启动独立后台。
- `disable`：关闭下次登录自启，当前程序继续运行。

两种自启模式互斥，设置不会立即启动程序；需要自动认证时，还应开启[普通模式的自动登录](guide.md#后台管理与自动启动)。

系统集成操作返回 JSON，失败时退出码非零。发生超时或结果未确认时，先重新查询状态。遇到自启任务冲突，请核实任务归属，不要覆盖或删除未知任务。

Linux 可用相同的 `integration status`、`integration path` 和 `integration autostart` 命令，省略 PowerShell 的路径前缀与 `.exe`。Linux 的 PATH 维护使用命令链接。服务托管和日志等级见 [systemd 用户服务](linux-portable.md#systemd-用户服务)，结果字段见[维护工具说明](manager.md)。

## 协议上报覆写

Dr.COM 支持通过 `--protocol-override-file PATH` 调整实现明确允许的认证报文上报字段及兼容参数。通常连接网络无需修改这些设置；GUI 可在「连接配置 → 高级」编辑持久覆写。

- **保存配置**：在 `config create` 或 `config update` 中传入覆写文件，后续使用该配置认证时继续生效，包括通过 GUI 建立的连接。
- **修改与清除**：`config update CONFIGURATION_ID --protocol-override-file PATH` 整体替换原覆写；清除时使用 `config update CONFIGURATION_ID --clear-protocol-override`，不会与文件内容逐字段合并。

保存配置中的覆写实际变化后，关联旧会话会退役，需要按需重新连接。

覆写仅调整认证报文中的允许字段，实际网卡、IP、MAC、DNS、路由和认证服务器保持原有设置。文件格式、字段限制和完整操作示例见[协议上报覆写](override.md)。

## 更新检查与下载

检查使用 GitHub Releases，CTL 以 JSON 输出结果。便携版可使用 `update check` 查找本包型的新版本，并从发行页下载后按[便携版更新步骤](installation.md#更新或移动便携版)迁移配置。RPM 和 DEB 使用系统包管理器安装新版。Windows 用户安装版支持程序内下载和发起安装。

便携版检查成功后会尝试清理当前目录对应的旧版更新下载缓存，不会替换程序文件。Windows 用户安装版在下次程序内升级前，会尝试清理上次已结束的安装工作目录和日志。如需排查安装问题，请在再次升级前保存日志。

| 命令 | 用途 |
| --- | --- |
| `update version` | 查询版本与构建标识 |
| `update check` | 检查匹配平台、包型和通道的版本 |
| `update status` | Windows 用户安装版查询缓存及安装执行状态 |
| `update download --candidate ID` | Windows 用户安装版在程序运行时下载并校验指定候选 |
| `update apply --candidate ID --confirm` | Windows 用户安装版确认应用已准备的更新 |
| `update recover --confirm` | 按更新记录重试已提交更新的旧产品清理 |

可在检查时用 `--channel stable|preview` 选择通道。Windows 用户安装版检查、下载和应用使用同一通道，候选编号取自检查结果。包型默认按当前布局选择。Linux 系统安装包检查时优先使用 HTTPS 代理环境变量；没有显式设置时可用桌面代理，Fedora 需安装 `libproxy-bin`，Debian 需安装 `libproxy-tools`。两种代理来源均遵守 `NO_PROXY`。

### Windows 安装版

Windows 系统安装版请使用同范围的 `-system-setup.msi` 手动升级，具体步骤见[更新现有安装](installation.md#更新现有安装)。以下应用内更新流程适用于用户安装版。

应用从 GitHub 检查当前架构的新版 MSI，使用程序内的发布者公钥核验发行清单和整包。卸载旧版与离线替换见[安装维护与迁移指南](installation.md#更新现有安装)。

先运行 `update check`，再用候选 ID 执行：

```powershell
.\sidraviactl.exe update download --candidate ID
.\sidraviactl.exe update apply --candidate ID --confirm
.\sidraviactl.exe update status
```

应用前请保存正在编辑的配置。校验通过后，程序会协调图形界面和后台退出，由 Windows Installer 更新到同一安装形态。返回 `handed_over` 表示更新工作进程已接管，最终结果用 `update status` 查询。后台和 GUI 会按更新前的运行状态尝试恢复。原先活动的持久配置可以恢复，包括多会话后台中的已保存连接；临时认证需重新发起。

遇到与准备、文件占用或安装相关的失败时，先按 `update status` 的提示重试。若提交后仍有旧产品待移除，可执行 `update recover --confirm`。离线替换可先卸载，再使用可信发行页上的同架构 MSI 重装。

## 命令速查

下表按命令组列出常用入口。`ID`、`PROFILE`、`USER`、`PATH` 均需替换为实际值；同一行用 `/` 分隔的项目表示不同命令，不应原样输入。

| 命令 | 用途 |
| --- | --- |
| `daemon status` / `start` / `stop` / `restart` | 后台状态及生命周期 |
| `profile list` | 查看内置机构 Profile |
| `config list` / `show ID` | 查询已保存配置的公开字段 |
| `config create` / `update ID` / `set-password ID` / `remove ID` | 配置和凭据管理 |
| `auth list` / `status ID` / `watch` | 查询或持续观察认证会话 |
| `auth start --profile PROFILE --username USER` | 交互式读取密码，发起不保存账号配置的一次性认证 |
| `auth start --config ID` / `--session ID` | 从保存配置或已有会话启动认证 |
| `auth stop ID` / `restart ID` / `remove ID` | 控制、清理会话 |
| `compose up/down --file PATH` | 按显式清单启动或停止多路认证 |
| `network interfaces` | 已观察网卡及地址 |
| `diagnostics export --output PATH` | 将诊断摘要写入新文件 |
| `cleanup status` / `apply --confirm TOKEN` | 预览或确认删除当前用户的本机数据 |
| `integration status/path/autostart` | 当前用户自启、PATH 管理 |
| `integration service ...` | Linux systemd 用户服务管理 |
| `update version` / `check` / `status` / `download --candidate ID` | 更新器版本、候选检查、缓存状态和校验下载 |
| `help [命令路径]` | 查看帮助，不启动后台；也支持公开命令的 `--help`、`-h` |

## 内部桥接与兼容入口

以下入口用于同包 GUI 与核心之间的内部协作，供开发和排障参考，不作为通用脚本接口。日常认证和自动化请使用前文公开命令；预发布版本可能调整内部契约。

| 内部命令 | 参数与职责 |
| --- | --- |
| `gui bootstrap --owner-pid PID [--log-level LEVEL]` | 正整数 PID 和由同一进程取得的 `SIDRAVIA_DESKTOP_OWNER_START` 创建代次必填，启动或确认 desktop 后台；日志等级省略则采用启动默认行为，显式值仅允许 `info`、`debug`、`trace` |
| `gui restart --owner-pid PID [--log-level LEVEL]` | PID 和创建代次均匹配的 GUI 所有者才能重启 desktop 后台；日志等级默认 `debug`，允许值同上 |
| `gui open-log-directory` | 无业务参数；在 Windows 或 Linux 打开当前实例已存在的日志目录，不创建目录、不启动后台 |
| 旧顶层 `status` | 已退役，仅提示改用 `daemon status` 并返回失败；旧脚本应更新命令 |

`gui bootstrap` 和 `gui restart` 成功时向 stdout 输出 `schemaVersion: 1` 的 JSON 连接文档，包含连接端点、运行 token、产品版本、构建标识、后台 PID、模式和日志等级。**运行 token 属于敏感信息，不要公开输出文档或将其附在问题反馈中。**

进入内部错误契约的失败会向 stderr 输出 JSON，包含 `schemaVersion` 和 `error.code/message`。对应退出码为：`2` 参数无效、`10` 客户端身份无效、`11` 平台不支持、`12` 模式冲突、`13` 构建不兼容、`14` 启动未确认、`15` 启动失败、`16` 输出失败。

并非所有失败都使用该 JSON 契约。命令行解析错误、打开日志目录失败等情况仍可能走普通 CTL 错误路径，不能仅凭调用了内部命令就假定 stderr 一定是 JSON。这些命令在帮助中隐藏，不应依赖帮助枚举发现它们。

## 帮助与退出结果

具体参数可以查询本机版本：

```powershell
.\sidraviactl.exe help
.\sidraviactl.exe help config create
.\sidraviactl.exe help config update
.\sidraviactl.exe help auth start
.\sidraviactl.exe help integration
.\sidraviactl.exe help update
```

**退出码**：公开命令成功返回 `0`，失败（包括用法错误）返回 `1`。成功仅表示该命令完成，不保证认证成功、网络可用或后台处于某个特定状态；应结合返回内容判断。内部桥接命令的特殊退出码见上一节。

**结果未知**：通信超时或中断后，先查询配置、会话或系统集成的实际状态，再决定是否重试。

**脚本读取**：普通查询输出用于终端阅读，不保证固定排版。仅对明确声明为 JSON 的结果按结构读取：系统集成 JSON 输出到 stdout，失败时还可能向 stderr 输出错误文本；诊断导出 JSON 写入目标文件，终端只显示完成提示。

**参数边界**：当前版本没有通用 `--json`、`--password`、`--version` 或 shell completion 命令。密码通过隐藏提示或受支持的 `--password-stdin` 传入，具体参数以本机版本帮助为准。自动登录冲突等启动提醒和错误可在标准错误输出出现；脚本应按各命令约定处理标准输出与退出码。

返回：[项目首页](../README.md) · [使用指南](guide.md) · [协议上报覆写](override.md) · [数据与隐私](privacy.md)

新提交的账号、密码只接受 ASCII `!` 到 `~`，不允许空格、中文、全角字符或控制字符。CTL 会明确拒绝，不自动 trim；stdin 密码以一行输入，行结束符不属于密码。旧配置读取/认证不因该输入规则改写凭据，显示名称不受此字符范围限制。
