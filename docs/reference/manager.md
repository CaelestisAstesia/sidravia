# 系统维护工具参考

`sidraviamanager` 用于管理当前用户的登录自启、命令入口及 Linux systemd 用户服务，随 Sidravia 的图形版和核心版提供。

日常系统集成操作推荐使用 `sidraviactl integration`，具体用法见[命令行参考](cli.md#integration系统集成)。

直接使用维护工具可以查询指定安装目录、单独检查安装布局，以及获取原始的 JSON 操作回执。

## 调用方式

已加入 PATH 时：

```bash
sidraviamanager --help
```

Windows PowerShell，在程序目录中：

```powershell
.\sidraviamanager.exe --help
```

Linux 便携版，在程序目录中：

```bash
./sidraviamanager --help
```

后文使用已加入 PATH 的程序名称。未加入 PATH 时，请替换为对应的调用路径。

无参数、`-h`、`--help` 或单独的 `help` 均显示顶层帮助。

维护目标默认为 `sidraviamanager` 所在的程序目录，与终端当前工作目录无关。操作使用当前用户的身份，通常无需管理员权限。

安装、更新和卸载软件包由安装器或系统包管理器负责。

## 查询安装状态

### 当前安装

```bash
sidraviamanager status
```

查询当前安装的布局、可用能力、用户命令入口及登录自启状态。

### 指定安装目录

将 `ABSOLUTE_DIRECTORY` 替换为需要查询的 Sidravia 程序目录的绝对路径：

```bash
sidraviamanager status --directory "ABSOLUTE_DIRECTORY"
```

该选项仅用于只读查询。写操作始终以维护工具自身所在的安装目录为目标。

目录路径不能包含双引号、回车、换行或 NUL 字符。

### 安装布局

```bash
sidraviamanager status --layout
```

仅检查当前副本的安装布局。

`--layout` 与 `--directory` 互斥。

以上查询均无需启动认证后台。

## 命令索引

下表为命令语法索引，省略程序名称 `sidraviamanager`。方括号表示可选项。

### 命令入口与登录自启

| 命令 | 作用 |
| --- | --- |
| `path enable` | 登记用户命令入口 |
| `path disable` | 撤销用户命令入口 |
| `autostart set gui` | 登录时启动图形界面和后台 |
| `autostart set daemon` | 登录时仅启动后台 |
| `autostart disable` | 撤销登录自启 |

Windows 的命令入口通过当前用户的 PATH 管理。Linux 便携版使用 `~/.local/bin` 中的命令链接；RPM 和 DEB 的系统命令入口由包管理器维护。

以上操作无需启动认证后台。登记图形界面自启需要当前安装包含图形程序。

### systemd 用户服务

以下命令仅适用于 Linux。

| 命令 | 作用 |
| --- | --- |
| `service status` | 查询服务状态与登记归属 |
| `service register` | 登记当前安装 |
| `service replace` | 将现有登记更换为当前安装 |
| `service unregister` | 停止服务并解除登记 |
| `service start` | 启动用户服务 |
| `service stop` | 停止用户服务 |
| `service restart [--log-level LEVEL]` | 重启用户服务 |
| `service enable` | 启用服务自启 |
| `service disable` | 禁用服务自启 |
| `service linger-on` | 开启当前账户的 linger |
| `service linger-off` | 关闭当前账户的 linger |
| `service takeover [--interrupt-session]` | 将后台移交 systemd 管理 |
| `service release [--interrupt-session] [--owner-pid PROCESS_ID]` | 将后台交回应用管理 |
| `service recover` | 恢复未完成的管理方式切换或安装更换 |
| `service discard --yes` | 放弃未完成的安装更换并解除登记 |
| `service discard-damaged --yes` | 清理损坏的切换记录 |

每个用户只有一份 Sidravia 服务登记。启动、停止、重启及切换操作应针对登记所属的安装执行。

`LEVEL` 可选 `info`、`debug` 或 `trace`。新登记的服务默认使用 `debug`；重启时省略此选项则沿用已登记的等级。

`--interrupt-session` 用于确认中断一次性认证。

`--owner-pid` 用于指定接管后台的 GUI 进程。默认值为 `0`，表示需要恢复后台运行时使用独立后台；指定 GUI 进程时使用符合身份要求的正整数进程 ID。

各项服务操作的前置条件、认证影响及恢复方式见[命令行参考](cli.md#integration系统集成)。

## JSON 回执

业务命令以 UTF-8 JSON 输出操作结果，帮助命令输出文本。

### 系统集成回执

常用字段如下：

| 字段 | 含义 |
| --- | --- |
| `version` | 回执格式版本，当前为 `1` |
| `ok` | 操作是否成功 |
| `code` | 操作结果代码 |
| `changed` | 操作是否产生变更 |
| `capabilities` | 当前安装支持的系统集成能力 |
| `directory` | 操作或查询的安装目录 |
| `installation` | 安装布局信息 |
| `pathEnabled` | 用户命令入口状态 |
| `autostart` | 登录自启状态 |

具体返回字段取决于所执行的操作。

### 用户服务回执

Linux 用户服务命令返回以下主要字段：

| 字段 | 含义 |
| --- | --- |
| `version` | 回执格式版本 |
| `ok` | 操作是否成功 |
| `code` | 操作结果代码 |
| `userService` | 用户服务状态 |
| `daemonPid` | 后台进程 ID，在适用时返回 |

通过 `sidraviactl integration service` 调用时，CLI 输出的是服务状态对象，而不是维护工具的完整回执。

脚本切换调用工具时，应同时调整 JSON 解析及退出码处理。

## 退出码

| 退出码 | 含义 |
| --- | --- |
| `0` | 命令成功 |
| `1` | 操作失败、平台不支持或输出失败 |
| `2` | 参数无效 |

操作失败时也可能返回 JSON。脚本应同时检查进程退出码、`ok` 和 `code`。

帮助命令正常返回 `0`。
