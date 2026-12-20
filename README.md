# Sidravia

[![最新版本（含预发行版）](https://img.shields.io/github/v/release/CaelestisAstesia/sidravia?include_prereleases&label=Version)](https://github.com/CaelestisAstesia/sidravia/releases)
[![Verify](https://github.com/CaelestisAstesia/sidravia/actions/workflows/verify.yml/badge.svg?branch=main)](https://github.com/CaelestisAstesia/sidravia/actions/workflows/verify.yml)
[![License](https://img.shields.io/badge/License-AGPL--3.0-blue)](LICENSE)

Sidravia 是适用于 Windows 和 Linux 的开源网络认证客户端，支持自动认证、断线重连和多份连接配置。你可以在图形界面中管理连接，也可以通过命令行运行独立后台或同时管理多路认证。

[下载](https://github.com/CaelestisAstesia/sidravia/releases) · [快速开始](docs/quick-start.md) · [使用指南](docs/guide.md) · [变更日志](CHANGELOG.md)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/dashboard-dark.png">
  <img src="docs/images/dashboard-light.png" alt="Sidravia 仪表盘的宽屏和窄屏视图，展示连接状态、网卡、连接时长和账户统计。图中均为演示数据。">
</picture>

## 下载安装

Windows 和 Linux 均提供 x86_64 和 ARM64 版本。初次使用推荐选择带图形界面的包，其中已包含命令行工具。

- **Windows** 推荐用户安装版。为所有用户安装时选择系统安装版。两者默认由应用管理后台，系统安装版还可以在设置中启用 Windows 服务。
- **Linux** 可选择 [Fedora RPM](docs/linux-rpm.md) 或 [Debian DEB](docs/linux-deb.md)。
- 两个平台都提供便携版。**便携版新配置默认在程序目录内明文保存密码**，请妥善保管目录和备份。

具体文件名见[选包说明](docs/quick-start.md#下载与安装)。本仓库的手册对应当前源码，已发布版本请以对应发行说明为准。

**升级到 0.8.0-alpha.1 前请自行备份。** 本次升级只保留兼容数据，不支持降级。详见[安装维护与迁移指南](docs/installation.md)。

## 协议与机构支持

| 连接配置中的机构 | 认证协议 | 适用情况 |
| --- | --- | --- |
| 吉林大学 | Dr.COM 5.2.1 | 默认选择 |
| 吉林大学（兼容版） | Dr.COM 5.2.0 | 需要使用旧协议时选择 |

其他网络即使使用同一认证产品，也可能需要不同的参数或协议适配。详见[协议说明](docs/protocols.md)。

## 文档

- [使用指南](docs/guide.md) · [常见问题](docs/troubleshooting.md) · [数据与隐私](docs/privacy.md)
- [命令行高级使用](docs/advance.md) · [多会话与组合清单](docs/advance.md#多会话与组合清单) · [系统维护工具](docs/manager.md) · [协议上报覆写](docs/override.md)
- [构建与测试](docs/development.md) · [架构](docs/architecture.md) · [设计原则](docs/development/design.md)

## 反馈与贡献

欢迎在 [Issues](https://github.com/CaelestisAstesia/sidravia/issues) 反馈问题或提出建议。报告故障时，请附上版本、操作系统、使用方式、复现步骤和错误提示；诊断信息的获取方法见[反馈说明](docs/troubleshooting.md#反馈问题)。分享前请遮住账号，不要上传密码、账号配置文件或原始认证日志。

也欢迎通过 Pull Request 贡献代码、文档和协议适配。参与开发前，可先阅读[构建与测试](docs/development.md)和[架构说明](docs/architecture.md)。

项目采用 [GNU AGPL v3](LICENSE) 开源许可证。

感谢 [drcom-generic](https://github.com/drcoms/drcom-generic) 项目及其贡献者公开的 Dr.Com 协议研究与适配资料。字体及第三方依赖的许可信息见[许可证与致谢](docs/acknowledgements.md)。
