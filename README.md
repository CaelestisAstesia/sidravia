# Sidravia

**网络接入认证客户端**

Sidravia 是一个开源的网络认证客户端，提供图形界面和命令行工具，支持登录自启、自动认证、断线重连和日志诊断。

当前内置 **吉林大学**和**吉林大学（实验性）**两份 Dr.COM 5.2.0 D 配置。实验性实现改进了登录、保活和注销，与不同校园部署的兼容性仍需分别验证。

Sidravia 使用共享的 Go 认证核心与 Flutter 桌面界面，面向 Windows 和 Linux。提供 Windows 和 Linux 的 x64、ARM64 制品。Linux 桌面依赖与安装方式见下方各平台指南。

[下载](https://github.com/CaelestisAstesia/sidravia/releases/tag/v0.7.0-alpha.2) · [快速开始](docs/quick-start.md) · [使用指南](docs/guide.md) · [变更日志](CHANGELOG.md)

## 使用

当前公开预发布版为 **[0.7.0-alpha.2](https://github.com/CaelestisAstesia/sidravia/releases/tag/v0.7.0-alpha.2)**。Windows、Fedora、Debian 及 Linux 便携版的文件名和架构对应关系见[发行页的选包表](https://github.com/CaelestisAstesia/sidravia/releases/tag/v0.7.0-alpha.2#选包)。

GUI 包同时提供图形界面和核心工具，支持保存及切换多份连接配置。只需使用终端或脚本时可选核心包。需要同时运行多路认证时，使用[命令行多会话](docs/advance.md#多会话与组合清单)。

支持从 0.6.0-alpha.1 起正向升级。更早的版本需卸载后重新安装和配置。返回旧版也需先卸载当前版本再重新安装，旧版不支持读取新版数据。升级前请查看[更新说明](docs/guide.md#更新移动与卸载)。

## 文档

- [Linux 便携版](docs/linux-portable.md) · [Fedora RPM](docs/linux-rpm.md) · [Debian DEB](docs/linux-deb.md)介绍运行依赖、系统集成和包管理。
- [使用指南](docs/guide.md)：连接设置、托盘、自启和公告。
- [常见问题](docs/troubleshooting.md)：连不上、断线与问题反馈。
- [数据与隐私](docs/privacy.md)：密码保存位置、日志和卸载数据。
- [命令行高级使用](docs/advance.md)：配置管理、认证操作、诊断与脚本。
- [系统维护工具](docs/manager.md)介绍用户命令、登录自启和后台服务的管理。
- [协议上报覆写](docs/override.md)：字段格式、保存和清除覆写。

开发相关：[构建与测试](docs/development.md) · [架构](docs/architecture.md) · [协议适配](docs/protocols.md)

## 反馈与贡献

欢迎在 [Issues](https://github.com/CaelestisAstesia/sidravia/issues) 反馈问题或提出建议。报告故障时，请附上版本、操作系统、使用方式、复现步骤和错误提示；诊断信息的获取方法见[反馈说明](docs/troubleshooting.md#反馈问题)。分享前请遮住账号，不要上传密码、账号配置文件或原始认证日志。

也欢迎通过 Pull Request 贡献代码、文档和协议适配。参与开发前，可先阅读[构建与测试](docs/development.md)和[架构说明](docs/architecture.md)。

项目采用 [GNU AGPL v3](LICENSE) 开源许可证。

感谢 [drcom-generic](https://github.com/drcoms/drcom-generic) 项目及其贡献者公开的 Dr.Com 协议研究与适配资料。字体及第三方依赖的许可信息见[许可证与致谢](docs/acknowledgements.md)。
