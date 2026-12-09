# 发版：签名与公证

[Releases](https://github.com/echoVic/cleanzo/releases) 里的 dmg 由维护者签名，并经过苹果公证。下面的步骤需要维护者的 Developer ID 证书；没有证书时怎么构建，见 README 的[「构建打包」](../README.md#构建打包)。

`bun run build:macos` 同时构建 Apple 芯片和 Intel 版，用 Developer ID 签名 .app 和 dmg（hardened runtime + 时间戳），把 dmg 提交苹果公证，再把公证票据装订到 dmg 和 .app 上，配置在 `mygo.config.ts` 的 `macos` 字段。构建机需要：

- 钥匙串里有 `Developer ID Application: Zijie Hu (8LH7PFQJ89)` 的证书和私钥（`security find-identity -v -p codesigning` 能列出来）
- 默认使用 notarytool 凭据档案 `notary`，也可通过 `MACOS_NOTARY_PROFILE` 指定已有档案。使用 `xcrun notarytool store-credentials notary --apple-id <Apple ID> --team-id 8LH7PFQJ89` 可创建档案，需要 App 专用密码。

公证通常要几分钟。

自动更新包用更新签名私钥签名。私钥不在仓库和 `mygo.config.ts` 里，发布时通过环境变量传入：

```sh
MYGO_UPDATER_PRIVATE_KEY="$(cat <私钥文件>)" bun run build:macos
```

没有私钥时只生成安装包。发布时从 `build/darwin-arm64` 和 `build/darwin-amd64` 分别上传 DMG、完整更新包、`update-darwin-<arch>.json`，以及已有同架构历史版本时生成的增量包。

检查产物：

```sh
version=0.7.1
for arch in arm64 amd64; do
  spctl -a -vvv -t exec "build/darwin-$arch/Cleanzo.app"
  xcrun stapler validate "build/darwin-$arch/cleanzo-$version-$arch.dmg"
done
```

## 产物的名字

DMG、Windows 安装包和更新包都用 `mygo.config.ts` 的 `slug`（`cleanzo`）命名。按构建出来的名字上传，如 `cleanzo-<v>-arm64.dmg`、`cleanzo-<v>-amd64.dmg`、`cleanzo-setup-<v>-amd64.exe`。

构建还会写出一行命令安装用的 `install.sh`（macOS）、`install.ps1`（Windows）和 `build/SHA256SUMS`。目前不上传这三个文件。要提供一行命令安装时，把它们和各平台合并后的 `SHA256SUMS` 一起上传到最新的 release；`install.ps1` 按构建出来的安装包名字查找，所以安装包不能改名。

## Windows

在同一台 Mac 上构建 Windows 10/11 x64 安装包。先安装 NSIS，确保 `makensis` 在 PATH 中；再用本地更新签名私钥构建：

```sh
MYGO_UPDATER_PRIVATE_KEY=… bun run build:windows
```

构建产物在 `build/windows-amd64/`。将以下文件按构建出来的名字上传到与 macOS 文件相同的 GitHub release：

- `cleanzo-setup-<v>-amd64.exe`
- `cleanzo-<v>-windows-amd64.tar.gz`
- 生成的 `.delta` 增量包
- `update-windows-amd64.json`

更新签名私钥只留在维护者的 Mac，绝不进入 CI。CI 构建仅用于 debug、未签名的冒烟检查，不作为正式发布包。Windows 安装包的代码签名可在 `mygo.config.ts` 的 `windows` 中配置 `certificate` 或 `signCommand`；未签名版本会触发 SmartScreen。

发布前检查 WebView2 缺失提示、按用户安装、已安装应用卸载器启动，以及明暗主题的冒烟截图。自动更新不会改写注册表中的首次安装版本号。
