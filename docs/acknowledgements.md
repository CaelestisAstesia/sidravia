# 许可证与致谢

Sidravia 采用 [GNU Affero General Public License v3](../LICENSE)。使用、修改和分发时请遵守许可证要求。

## 协议参考

感谢 [drcom-generic](https://github.com/drcoms/drcom-generic) 项目及其贡献者公开的 Dr.Com 协议研究与适配资料，为本项目理解和核对协议行为提供了参考。

## 字体

普通 GUI 使用平台默认字体与系统回退字体，不随包分发中文字体。

运行状态快照使用 Source Code Pro Regular（SIL Open Font License 1.1），许可证见
[SourceCodePro-LICENSE.md](../gui/assets/fonts/SourceCodePro-LICENSE.md)。随包文件保留原始字体，
来自 Fedora 官方 `adobe-source-code-pro-fonts` 2.042.1.062.1.026-10.fc45 包；程序许可页也可查看。

## 第三方依赖

Go 依赖见 [go.mod](../go.mod)，Flutter 依赖见 [gui/pubspec.yaml](../gui/pubspec.yaml)。各组件的使用与分发遵循各自许可证。发行包中的 [THIRD-PARTY-NOTICES.txt](../THIRD-PARTY-NOTICES.txt) 汇总 Go 工具链及实际随包 Go 依赖的声明。GUI 载荷另带 Flutter、字体及相应原生依赖的许可材料，请随相应组件保留。Linux 使用系统 libsecret。Windows 的 MSI 使用固定的 [msitools／Wixl 构建工具](../packaging/windows/msi/build-toolchain.sh) 生成。

返回[项目首页](../README.md)。
