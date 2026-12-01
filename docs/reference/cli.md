# 命令行参考

本文列出 `sidraviactl` 的公开命令、参数及主要行为约束。

常见任务的操作示例见[命令行使用手册](../cli.md)。

## 调用方式

如果 `sidraviactl` 已加入当前用户的 PATH，可直接执行：

```sh
sidraviactl --help
```

也可以在程序目录中调用：

- Windows PowerShell：`.\sidraviactl.exe`
- Linux 便携版：`./sidraviactl`
- Linux RPM、DEB 安装版：`sidraviactl`

使用 `-h`、`--help` 或 `sidraviactl help <命令路径>` 查询帮助。

命令中的 `<configuration-id>`、`<session-id>`、`<profile-id>` 等表示需要替换的参数。

一般命令不需要管理员权限。Linux 专有的 `integration service` 命令用于管理 systemd 用户服务。

## 命令树

```text
sidraviactl
├── daemon
│   ├── status
│   ├── start
│   ├── stop
│   └── restart
├── auth
│   ├── list
│   ├── watch
│   ├── start
│   ├── status <session-id>
│   ├── business <session-id>
│   ├── stop <session-id>
│   ├── restart <session-id>
│   └── remove <session-id>
├── config
│   ├── list
│   ├── show <configuration-id>
│   ├── create
│   ├── update <configuration-id>
│   ├── set-password <configuration-id>
│   └── remove <configuration-id>
├── profile
│   └── list
├── network
│   └── interfaces
├── diagnostics
│   └── export
├── integration
│   ├── status
│   ├── path
│   │   ├── enable
│   │   └── disable
│   ├── autostart
│   │   ├── set gui
│   │   ├── set daemon
│   │   └── disable
│   └── service (Linux)
└── update
    ├── version
    ├── check
    ├── download
    ├── status
    ├── apply
    └── recover
```

除 `integration service` 外，公开命令在 Windows 和 Linux 的 GUI、Core 安装形态中共用。具体操作是否可用，还取决于安装布局、后台管理方式及系统能力。

旧的顶层 `status` 入口不再作为公开命令使用。查询后台状态请使用 `daemon status`。

## daemon：后台进程

| 命令 | 语法 | 行为 |
|---|---|---|
| status | `daemon status` | 查询后台进程状态。后台已停止也是可报告的状态，不代表认证成功。 |
| start | `daemon start [--log-level info\|debug\|trace]` | 启动独立后台。已运行时报告已有实例。如果当前安装已登记 systemd 用户服务，则拒绝启动，并提示使用 `sidraviactl integration service start`。 |
| stop | `daemon stop` | 停止独立后台或已登记的 systemd 用户服务，保留持久配置。 |
| restart | `daemon restart [--log-level info\|debug\|trace]` | 重启独立后台，会中断认证；独立后台未运行时直接启动。如果当前安装已登记 systemd 用户服务，则通过用户服务执行重启。 |

`--log-level` 设置子进程日志等级，默认 `debug`。

GUI 管理的后台不能被独立 CLI 后台接管。GUI 管理模式与独立后台之间的切换需要先停止原有独立后台。

## auth：认证会话

### 命令

| 命令 | 语法 | 行为 |
|---|---|---|
| list | `auth list` | 列出当前后台保留的全部 Session。 |
| watch | `auth watch` | 持续观察最新 Session 与网络状态。 |
| start | 见下文 | 创建一次性认证、从配置启动或确保已有 Session 运行。 |
| status | `auth status <session-id>` | 查询指定 Session 的公开状态。 |
| business | `auth business <session-id>` | 查询服务器账户统计及最近文字通知，输出 JSON。 |
| stop | `auth stop <session-id>` | 停止 Session，但保留会话记录。 |
| restart | `auth restart <session-id>` | 重新启动指定的 retained Session。 |
| remove | `auth remove <session-id>` | 停止并移除 Session 记录。 |

`auth list`、`status`、`business` 和 `watch` 只连接已有后台。

`auth business` 的统计内容取决于服务器返回的数据。没有统计信息不代表认证失败。

### auth start

`auth start` 有三种互斥调用形式：

**一次性认证：**

```sh
sidraviactl auth start --profile <profile-id> --username <username> [--password-stdin]
```

不使用 `--password-stdin` 时，密码通过终端隐藏输入。

一次性认证不创建持久配置。

**从保存配置启动：**

```sh
sidraviactl auth start --config <configuration-id>
```

从指定配置发起认证，或确保该配置对应的 Session 正在运行。

**确保已有 Session 运行：**

```sh
sidraviactl auth start --session <session-id>
```

### auth start 选项

| 选项 | 含义 |
|---|---|
| `--profile <profile-id>` | 机构 Profile ID。 |
| `--username <username>` | 认证账号。 |
| `--password-stdin` | 从标准输入读取密码。 |
| `--interface-id <id>` | 指定网卡 ID，须与 IPv4 选项配对。 |
| `--local-ipv4 <IPv4>` | 指定网卡的本地 IPv4，须与网卡选项配对。 |
| `--session <session-id>` | 确保已有 Session 运行。 |
| `--config <configuration-id>` | 从持久配置启动或确保 Session 运行。 |

指定网卡时必须同时提供 `--interface-id` 和 `--local-ipv4`。不可用时程序会等待，不会自动切换到其他网卡或地址。

命令只返回初始 Snapshot 和 Session ID，不等待认证完成。应继续使用 `auth status <session-id>` 查询结果。

一次性认证、保存配置认证和确保现有 Session 运行三种形式不能混用。

当前只允许一个活动认证会话。其他 Session 正在认证或连接时，新的认证可能冲突。

### auth watch

`auth watch` 可连接当前安装可访问的独立后台、已登记的 systemd 用户服务或同一安装由 GUI 管理的后台，持续显示最新 Session 与网络状态。

后台可以合并更新。连接中断后，观察命令会尝试重新连接并显示新的初始状态。

按 `Ctrl+C` 仅停止观察，不会撤销认证或断开网络。

### Session ID

Session ID 属于当前后台进程：

- `auth stop` 后，Session 记录仍然保留。
- `auth remove` 后，该 ID 失效。
- 后台重启后，旧 ID 不能再代表原连接，编号可能被重新使用。

不要将 Session ID 当作持久配置标识。需要在后台重启后重新连接时，使用 Configuration ID。

## config：持久认证配置

### 命令

| 命令 | 语法 | 行为 |
|---|---|---|
| list | `config list` | 列出认证配置。 |
| show | `config show <configuration-id>` | 显示指定配置摘要。 |
| create | `config create` | 创建持久配置。 |
| update | `config update <configuration-id>` | 更新配置字段。 |
| set-password | `config set-password <configuration-id>` | 更新认证密码。 |
| remove | `config remove <configuration-id>` | 停止关联 Session 并删除配置。 |

`config list` 和 `config show` 查询已有后台中的配置。

配置 ID 是持久标识，可以跨后台重启使用。

### config create

交互模式：

```sh
sidraviactl config create
```

非交互模式：

```sh
sidraviactl config create \
  --id campus \
  --profile jlu \
  --username <username> \
  --password-stdin
```

非交互创建必须提供配置 ID、Profile、账号和 `--password-stdin`。

### config create 选项

| 选项 | 含义与默认值 |
|---|---|
| `--id <id>` | 配置 ID。交互模式可输入。必须唯一。 |
| `--profile <profile-id>` | 机构 Profile ID。交互模式可选择。 |
| `--username <username>` | 认证账号。交互模式可输入。 |
| `--name <display-name>` | 显示名称。 |
| `--password-stdin` | 从标准输入读取密码；非交互模式必需。 |
| `--password-storage keyring\|plaintext` | 密码保存方式，默认 `keyring`。 |
| `--interface-id <id>` | 指定网卡，与 IPv4 选项配对。 |
| `--local-ipv4 <IPv4>` | 指定本地 IPv4，与网卡选项配对。 |
| `--auto-login` | 开启自动登录，默认关闭。 |
| `--auto-reconnect[=true\|false]` | 自动重连，默认开启。 |
| `--allow-insecure-storage` | 明确确认未受保护存储的风险。 |
| `--protocol-override-file PATH` | 从文件读取协议覆写 JSON 对象。 |

交互模式默认采用自动网卡绑定，并可根据已观察到的网卡选择接口和 IPv4。

非交互模式不提示网卡选择，未指定绑定时默认自动选择。

`--interface-id` 与 `--local-ipv4` 必须同时提供。

新配置默认关闭自动登录、开启自动重连，密码默认保存在系统密钥环。

`--password-storage plaintext` 用于选择明文文件存储；`--allow-insecure-storage` 是对未受保护存储风险的明确确认，两者不是同一个选项。

密码不得作为命令行参数传递。

### config update

```sh
sidraviactl config update <configuration-id>
```

无选项的交互入口用于修改显示名称。

可通过选项更新指定字段：

```sh
sidraviactl config update campus --auto-login true
sidraviactl config update campus --auto-reconnect false
```

主要选项：

| 选项 | 含义 |
|---|---|
| `--name <display-name>` | 修改显示名称。 |
| `--profile <profile-id>` | 修改机构 Profile。 |
| `--username <username>` | 修改认证账号。 |
| `--interface-id <id>` | 指定网卡，须与 IPv4 选项配对。 |
| `--local-ipv4 <IPv4>` | 指定本地 IPv4。 |
| `--automatic-binding` | 恢复自动选择网卡，与显式绑定互斥。 |
| `--auto-login true\|false` | 设置自动登录。 |
| `--auto-reconnect true\|false` | 设置自动重连。 |
| `--protocol-override-file PATH` | 用文件内容替换整个协议覆写对象。 |
| `--clear-protocol-override` | 清除协议覆写，恢复协议默认值。 |
| `--allow-insecure-storage` | 确认未受保护存储风险。 |

`--protocol-override-file` 与 `--clear-protocol-override` 互斥。

协议覆写输入必须是严格 JSON 对象，最大 16384 字节。替换操作会覆盖整个覆写对象，不是增量合并。

修改认证身份、网卡绑定或实际协议覆写可能结束关联旧会话，但不会自动使用新配置重新连接。

单独修改自动重连策略不会影响当前连接和正在进行的重试，新策略在下次使用该配置发起连接时生效。

### config set-password

```sh
sidraviactl config set-password <configuration-id>
```

交互模式下在终端隐藏输入密码。

非交互模式：

```sh
sidraviactl config set-password campus --password-stdin
```

选项：

- `--password-stdin`：从标准输入读取密码。
- `--password-storage keyring|plaintext`：选择密码存储方式。
- `--allow-insecure-storage`：确认未受保护存储风险。

密钥环不可用、存储保护不足或凭据不合法时，操作可能失败。

### config remove

```sh
sidraviactl config remove <configuration-id> [--yes] [--allow-insecure-storage]
```

删除配置及其关联密码，并停止关联 Session。

交互模式需要确认删除；非交互模式使用 `--yes` 明确确认。

`--allow-insecure-storage` 用于确认未受保护存储风险，不等同于 `--yes`。

### 配置与会话关系

可以保存多份配置，但同一时间只允许一个活动认证会话，也只能有一份配置启用自动登录。

`auth remove` 删除 Session 记录，不删除配置。

`config remove` 删除持久配置及其关联凭据，影响范围更大。

## profile：机构 Profile

```sh
sidraviactl profile list
```

列出已加载的机构 Profile 摘要。

Profile ID 用于 `auth start`、`config create` 和 `config update`。

当前内置吉林大学普通 Profile ID 为 `jlu`。

## network：网络接口

```sh
sidraviactl network interfaces
```

列出后台已观察到的网卡及 IPv4 候选。

显式绑定时，应使用同一接口对应的有效 IPv4 地址。

运行期间若指定接口或地址不可用，程序会等待，不会自动回退到其他接口或地址。

## diagnostics：诊断导出

```sh
sidraviactl diagnostics export --output PATH [--full]
```

| 选项 | 含义 |
|---|---|
| `--output PATH` | 必填，指定一个尚不存在的目标文件。 |
| `--full` | 导出完整运行状态，可能包含账号、网卡和网络地址。 |

默认导出脱敏诊断摘要。

命令写入 JSON 文件，不覆盖已有目标。目标已存在、无法创建或无法取得所需数据时会失败。

该命令从当前安装可访问的独立后台、已登记的 systemd 用户服务或同一安装由 GUI 管理的后台读取诊断信息。导出会在本地创建新文件，不会启动后台或改变认证会话。

## integration：系统集成

### integration status

```sh
sidraviactl integration status
```

查询当前用户的实际系统集成状态，输出 JSON。

### path：命令入口

```sh
sidraviactl integration path enable
sidraviactl integration path disable
```

启用或撤销当前用户的命令入口。

- Windows 修改当前用户 PATH，通常需要重新打开终端。
- Linux 便携版在 `~/.local/bin` 建立指向当前安装的命令链接，该目录必须已加入 PATH。
- RPM、DEB 安装版由系统包提供 `/usr/bin` 命令入口，无需额外登记。

命令入口发生冲突、目标安装不存在或系统写入失败时，操作会报错。

### autostart：登录自启

```sh
sidraviactl integration autostart set gui
sidraviactl integration autostart set daemon
sidraviactl integration autostart disable
```

| 命令 | 行为 |
|---|---|
| `set gui` | 登录时启动图形界面与后台。 |
| `set daemon` | 登录时仅启动后台。 |
| `disable` | 撤销登录自启登记。 |

设置 GUI 自启要求对应的图形程序存在。

修改自启登记不会立即发起认证。认证是否自动进行，还取决于保存配置的自动登录设置。

### service：systemd 用户服务

仅 Linux 支持。

```sh
sidraviactl integration service <command>
```

服务由当前用户管理。每个用户只有一份 Sidravia 服务登记。

**查询与登记**

| 命令 | 行为 |
|---|---|
| `status` | 查看服务状态及登记所属安装。 |
| `register` | 登记当前安装。 |
| `replace` | 将现有登记更换为当前安装。 |
| `unregister` | 停止服务并解除登记。 |

执行 `replace` 或 `unregister` 前，应先通过 `status` 确认登记所属安装。

`unregister` 不会关闭账户级 linger。

**服务运行**

| 命令 | 语法 | 行为 |
|---|---|---|
| `start` | `service start` | 启动用户服务。 |
| `stop` | `service stop` | 停止服务并中断认证。 |
| `restart` | `service restart [--log-level VALUE]` | 重启服务并中断认证，可指定日志等级。 |

日志等级可选 `info`、`debug`、`trace`。

**服务自启与 linger**

| 命令 | 行为 |
|---|---|
| `enable` | 启用用户服务自启。 |
| `disable` | 禁用用户服务自启。 |
| `linger-on` | 开启当前账户的 linger。 |
| `linger-off` | 关闭当前账户的 linger。 |

linger 影响当前用户的其他 systemd 用户服务，不仅是 Sidravia。

登录前运行还取决于网络、用户目录和密码是否可用。开启 linger 不等于保证这些资源已经准备就绪。

**管理方式切换**

```sh
sidraviactl integration service takeover [--interrupt-session]
sidraviactl integration service release [--interrupt-session] [--owner-pid VALUE]
```

在应用管理和 systemd 服务管理之间移交后台。

切换可能中断认证，并尝试根据原有配置和连接意图恢复。

如果正在运行一次性认证，需要明确提供 `--interrupt-session` 才允许中断。

`release` 可以通过 `--owner-pid` 指定需要接管后台的 GUI 进程。

**恢复与清理**

| 命令 | 语法 | 行为 |
|---|---|---|
| `recover` | `service recover` | 重试中断的服务管理切换。 |
| `discard` | `service discard --yes` | 放弃中断的安装更换并解除登记。 |
| `discard-damaged` | `service discard-damaged --yes` | 清除损坏的切换记录，但保留当前登记。 |

这些命令只应在对应的中断或损坏状态下使用。

## update：软件更新

### 命令

| 命令 | 语法 | 行为 |
|---|---|---|
| version | `update version` | 显示版本和构建标识。 |
| check | `update check [选项]` | 检查适用于当前安装的版本。 |
| download | `update download --candidate ID [选项]` | 下载并校验指定候选。 |
| status | `update status [选项]` | 查看更新缓存和状态。 |
| apply | `update apply --candidate ID --confirm [选项]` | 应用已确认的更新。 |
| recover | `update recover --confirm [选项]` | 重试受支持的 Windows Installer 旧版清理。 |

### 通用选项

| 选项 | 含义 |
|---|---|
| `--channel stable\|preview` | 更新通道，默认随构建设置。 |
| `--package VALUE` | 更新包类型，通常由安装布局自动确定。 |
| `--candidate ID` | 使用 `update check` 返回的候选编号。 |
| `--confirm` | 明确确认应用或恢复操作。 |

`download` 和 `apply` 应使用同一检查结果的候选编号，并保持相同的更新通道和包类型。

Windows MSI 安装版支持应用内更新。

RPM 和 DEB 使用系统包管理器更新。

便携版可以检查新版，但不支持通过 CLI 原位下载并替换。应从发行页面下载新归档，按便携版更新步骤迁移。

Windows 便携版与 Linux 便携版同样遵循手动替换方式。

`recover` 仅适用于支持的 MSI 安装及对应恢复状态。

### 更新结果

更新命令提供 JSON 结果，包含：

- `schemaVersion`
- `ok`
- `code`
- 可选的 `message`
- 可选的 `result`

命令返回或产生 JSON 不代表业务操作一定成功，必须同时检查退出码和结果字段。

`update apply` 返回也不代表安装已经完成。执行后应再次查询：

```sh
sidraviactl update status
sidraviactl update version
```

## 后台连接与命令副作用

### 只读查询

以下命令只查询当前安装可访问的既有后台，包括独立后台、已登记的 systemd 用户服务和同一安装由 GUI 管理的后台。查询不会主动启动后台。

- `auth list`
- `auth status`
- `auth business`
- `auth watch`
- `config list`
- `config show`
- `profile list`
- `network interfaces`
- `diagnostics export`

`daemon status` 用于查询后台进程状态。

后台未运行时，应根据实际管理方式明确启动。

### 可能启动后台的写操作

配置写操作以及以下认证操作可能尝试启动独立后台：

- `auth start`
- `auth stop`
- `auth restart`
- `auth remove`

因此，即使 `auth stop` 或 `auth remove` 看起来只是清理操作，也不能将其当作只读状态探测。

执行状态变更前，建议先查询：

```sh
sidraviactl daemon status
sidraviactl auth list
```

预先查询不能完全消除后台并发退出的可能。

已登记 systemd 用户服务时，CLI 写操作连接该服务；服务已停止时，应显式启动服务。

GUI 管理的后台可以供同安装的观察命令读取，但认证写操作不能将其当作独立后台接管。

### 配置 ID 与 Session ID

- Configuration ID：持久配置的标识，可以跨后台重启继续使用。
- Session ID：当前后台进程中的认证会话标识。

停止 Session 不会立即使其 ID 失效；移除 Session 后，该 ID 失效。

后台重启后，旧 Session ID 不能代表原有连接，编号可能重新使用。

多份配置可以同时保存，但只能有一个活动认证会话，也只能有一份配置启用自动登录。

## 脚本与输出约定

### 密码输入

不要把密码作为命令行参数传递。

交互模式使用终端隐藏输入。非交互模式使用 `--password-stdin`，由受信任的秘密管理程序通过标准输入提供单行密码。

非交互删除使用 `--yes`。

`--password-storage plaintext` 选择明文存储；`--allow-insecure-storage` 用于明确确认未受保护存储的风险。两者含义不同。

### 输出流

- 常规成功结果写入 stdout。
- 提示、告警和错误写入 stderr。
- 没有全局 `--json` 选项。
- `auth business`、`integration` 和 `update` 提供 JSON 结果。
- `diagnostics export` 将 JSON 写入指定文件。
- `auth status`、`auth list` 和 `auth watch` 是面向人的状态输出。

系统集成与更新命令在业务失败时仍可能输出 JSON。不能仅凭 stdout 有内容判断操作成功。

### 退出码

公开命令通常返回：

- `0`：命令执行成功。
- `1`：参数或运行失败。

具体业务结果还应结合命令输出判断。解析失败或子程序无法启动时，可能没有 JSON 输出。

CLI 不提供全局 `--json`、认证成功专用退出码、公开的 `--wait` 或 `--timeout`。

### 等待认证结果

`auth start` 返回初始 Snapshot，不等待认证完成。

需要判断认证是否成功时，应查询同一 Session 的状态，或使用 `auth watch` 观察变化。

脚本若需要限时等待，应自行管理截止时间和观察进程。

停止 `auth watch` 只会结束观察，不会撤销认证。

### 更新结果

`update apply` 的命令返回不代表安装最终完成。脚本应继续查询 `update status` 和 `update version`，确认实际状态。

---

常见操作见[命令行使用手册](../cli.md)。
