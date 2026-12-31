# Cleanzo

简体中文 | [English](README.en.md)

**看得懂 AI 和开发工具吃了多少空间，删了还能拿回来的 macOS / Windows 清理器。**

免费开源（MIT）· 原生 Go 单二进制，安装包约 10 MB · 不需要管理员权限 · 没有账号、没有遥测 · 清理前列出每一类，随时可以停

[![Release](https://img.shields.io/github/v/release/echoVic/cleanzo?label=release&color=2ea043)](https://github.com/echoVic/cleanzo/releases)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)
![macOS 13+ Apple 芯片与 Intel](https://img.shields.io/badge/macOS-13%2B%20Apple%20Silicon%20%7C%20Intel-black)
![Windows 10/11 x64](https://img.shields.io/badge/Windows-10%2F11%20x64-0078D6)

![垃圾清理：按分组列出可清理的内容，勾选后确认](docs/screenshots/0.7.0/clean-light.png)

## 安装

Apple 芯片 Mac 也可以用 Homebrew：

```sh
brew install --cask echoVic/tap/cleanzo
```

也可以从 [Releases](https://github.com/echoVic/cleanzo/releases) 下载：

- **macOS 13+**：Apple 芯片下载 `cleanzo-<版本>-arm64.dmg`，Intel 芯片下载 `cleanzo-<版本>-amd64.dmg`。打开后将 Cleanzo 拖进「应用程序」。DMG 已用 Developer ID 签名并经 Apple 公证。
- **Windows 10/11 x64**：`cleanzo-setup-<版本>-amd64.exe`，按用户安装。需要 WebView2（Windows 11 自带）；安装包未签名时 SmartScreen 可能提示，选「更多信息」→「仍要运行」。

## 功能

- **垃圾清理**：按系统垃圾、应用缓存、浏览器缓存、更新残留、开发工具、需要确认和自定义目录分组，可以逐项展开、随时停止。可再生的缓存直接删除，你自己的文件只移进废纸篓。可以按要腾出的空间（比如 20 GB）自动勾上刚好够的那些行；确认框写明每一行清掉以后靠什么回来；清过的行会写上次是几天前清的、是不是又长回来了。还覆盖 Docker/Podman 构建缓存、Xcode 模拟器运行时，以及 Windows 的 Scoop/WinGet 缓存。
- **AI 与开发工具**：Claude Code、Codex、TRAE、ZCode、OpenCode、Antigravity CLI 的会话和缓存，Ollama、Hugging Face、LM Studio、llama.cpp、Jan、ComfyUI 的本地模型（也支持自定义模型目录），以及 npm、pnpm、Bun、uv、pip、Cargo、Go、Xcode 等缓存。模型默认不勾选。
- **Claude Code 的「运行中」和 agent worktree**（macOS）：列出开着的会话和已关闭的会话留下的进程（开发服务器这类，带端口），逐个确认后手动结束；Claude Code、Codex、ZCode 和 OpenCode 在仓库里建的 worktree 可以整个移进废纸篓，分支留在仓库里，带着没提交改动的会写明，在用的不能勾选。运行中面板可以按全部、MCP 或残留进程筛选。
- **空间与文件**：磁盘用量和占最大空间的目录，可以展开、勾选后移入废纸篓；另有按大小扫描的大文件和相似照片分组。
- **应用**：一个列表看版本、占用、上次打开和 7 天增长；支持 App Store、Homebrew、Sparkle、electron-updater 的更新检查，也能卸载应用、找出残留。macOS 上默认只卸载应用本体，数据可另行勾选。匹配到挂载的安装盘时，也可以一并推出。
- **系统状态与进程**（macOS）：芯片、内存、磁盘、网络、电池和散热读数；进程按 App 合并，看清谁在吃 CPU 和内存；菜单栏可以放 CPU、内存、网络等读数。磁盘快满时，状态页会写明有多少缓存和日志可以放心清，列出清单确认后就地清掉。系统数据会按容器与虚拟机镜像、Xcode、AI 工具与本地模型、应用缓存、应用支持与容器、交换文件和本地时间机器快照拆开；快照项给出精简命令。
- **保持清醒**（macOS / Windows）：从菜单栏或设置页临时阻止系统睡眠，可选 1、2、4 小时或一直保持；生效时显示剩余时间，到点自动恢复。
- **技能**：汇总 `~/.agents`、Claude Code、Codex、Gemini CLI、OpenCode 等工具的技能目录，标出失效软链、重复和已分叉的副本。
- **命令行与 MCP**：无界面 CLI 提供 `status`、`scan`、`ai scan`、`ai running`、`clean`、`mcp`、`version`；`clean` 默认 dry-run，只清理安全项；`cleanzo mcp` 启动 stdio MCP server，仓库里附带 Cleanzo agent skill。
- **中英文界面**，可跟随系统；外观支持浅色、深色和跟随系统。

## 命令行与 MCP

无界面 CLI 和 stdio MCP server 在同一个可执行文件里，适合脚本和 AI agent：

```sh
cleanzo status --json                   # CPU、内存、磁盘和「保持清醒」状态
cleanzo scan --json                     # 垃圾、开发工具、容器与模拟器
cleanzo ai scan --models --json         # AI 工具的会话、缓存和本地模型
cleanzo ai running --json               # 开着的会话、残留进程和 MCP server
cleanzo clean --safe --dry-run --json   # 默认就是预览：列出会清什么
cleanzo clean --safe --yes --json       # 确认后只清安全项
cleanzo mcp                             # stdio MCP server
```

`clean` 默认只预览；真正清理要同时给 `--safe` 和 `--yes`，并且只处理默认勾选的缓存与日志，下载、桌面、文稿这类个人文件不在 CLI 的清理范围。全部参数和 MCP 接入方式见 [Cleanzo agent skill](skills/cleanzo/SKILL.md)。

## 安全

内置清理只在用户主目录和用户临时目录内进行（Homebrew 自己执行的清理除外）；用户在设置中添加的自定义目录与自定义 AI 模型目录，在避开盘符/卷根目录、系统目录、其他用户目录、云盘同步目录、网络/移动盘及软链/联接点的前提下，也支持非系统盘的本地固定磁盘子目录（Windows）或本地可写 `/Volumes/<磁盘>/<子目录>`、`/Users/Shared/<子目录>`（macOS），且内容一律只移进废纸篓或回收站。主目录、`~/Library`、文稿、桌面等用户文件夹本身，以及钥匙串、iCloud 和其他云盘同步目录、邮件、信息、照片图库、`~/.ssh` 都不碰。正在使用的文件、查不出占用的文件和运行中的应用会跳过；移进废纸篓的内容可以恢复。

## 开发

需要 Go（版本见 `go.mod`）和 Bun（版本见 `.bun-version`）。

```sh
bun install --frozen-lockfile
bun run dev        # 开发模式，带热更新
```

检查（与 CI 一致）：

```sh
test -z "$(gofmt -l .)" && go vet ./...
go test -race -count=1 ./...
bun run typecheck
bun run test:web
bun run build:web
```

`bun run build` 会签名并公证，需要 `mygo.config.ts` 里的 Developer ID 证书，只有存着证书的机器能完成；没有证书时用 `bun run build -- -sign=- -skip-notarize` 构建只给自己用的版本。Windows 用 `bun run build:windows`。图标以 `public/favicon.svg` 为源，改完运行 `bun run generate:icon`。

## 文档

- [CHANGELOG](CHANGELOG.md)：各版本变化
- [发版步骤](docs/RELEASING.md)：签名、公证和发布
- [Windows 测试素材](docs/qa/README.md)：实机报告与截图

## 致谢

- 把进程归到 Claude Code 会话的思路来自 [seshka](https://github.com/jigjoy-ai/seshka)（MIT）。

## 打赏

如果 Cleanzo 帮到了你，可以扫码请我喝杯咖啡，金额随意。

<img src="https://cleanzo.echovic.com/assets/support/wechat.png" alt="微信收款码" width="200">

打赏为自愿馈赠，不提供任何商品或服务，也不解锁任何功能。

## 许可

[MIT](LICENSE)
