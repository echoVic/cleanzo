# Cleanzo

[简体中文](README.md) | English

**A macOS / Windows cleaner that shows how much space AI and developer tools take, and lets you get it back.**

Free and open source (MIT) · a single native Go binary, installer about 10 MB · no administrator rights · no account, no telemetry · every item is listed before anything is deleted, and you can stop at any time

[![Release](https://img.shields.io/github/v/release/echoVic/cleanzo?label=release&color=2ea043)](https://github.com/echoVic/cleanzo/releases)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)
![macOS 13+ Apple silicon and Intel](https://img.shields.io/badge/macOS-13%2B%20Apple%20Silicon%20%7C%20Intel-black)
![Windows 10/11 x64](https://img.shields.io/badge/Windows-10%2F11%20x64-0078D6)

![Junk cleanup: items grouped, selected, and confirmed](docs/screenshots/0.7.0/clean-light.png)

## Install

On Apple silicon Macs, you can also use Homebrew:

```sh
brew install --cask echoVic/tap/cleanzo
```

Or download from [Releases](https://github.com/echoVic/cleanzo/releases):

- **macOS 13+**: Download `cleanzo-<version>-arm64.dmg` for Apple silicon or `cleanzo-<version>-amd64.dmg` for Intel. Open the DMG and drag Cleanzo into Applications. The DMGs are signed with a Developer ID and notarized by Apple.
- **Windows 10/11 x64**: `cleanzo-setup-<version>-amd64.exe`, installed per user. It needs WebView2 (included in Windows 11). The installer isn't signed, so SmartScreen may warn; choose More info → Run anyway.

## Features

- **Junk cleanup**: grouped into system junk, app caches, browser caches, update leftovers, developer tools, items that need confirmation, and custom folders. Expand each item and stop at any time. Regenerable caches are deleted; your own files only go to the Trash. Name an amount to free up (say 20 GB) and it selects just enough rows; the confirmation says what brings each row back; a row cleaned before says how many days ago and whether it grew back. It also covers Docker/Podman build caches, Xcode simulator runtimes, and Windows Scoop/WinGet caches.
- **AI and developer tools**: sessions and caches from Claude Code, Codex, TRAE, ZCode, OpenCode and Antigravity CLI; local models for Ollama, Hugging Face, LM Studio, llama.cpp, Jan and ComfyUI (plus custom model folders); and caches from npm, pnpm, Bun, uv, pip, Cargo, Go and Xcode. Models are unchecked by default.
- **Claude Code's Running tab and agent worktrees** (macOS): lists open sessions and the processes closed sessions left running (dev servers and the like, with their ports), each ended by hand after a confirmation; worktrees that Claude Code, Codex, ZCode and OpenCode made in your repositories can be moved to the Trash whole, with the branch left in the repository, uncommitted changes called out, and worktrees in use left unselectable. The Running tab can filter by all, MCP or leftover processes.
- **Space and files**: disk usage and the largest folders, which can be expanded and moved to the Trash; large-file scans by size and groups of similar photos.
- **Apps**: one list with version, size, last opened and seven-day growth; update checks through the App Store, Homebrew, Sparkle and electron-updater, plus uninstalling and finding leftovers. On macOS, uninstalling keeps app data by default. Removing the data and ejecting a matching installer disk are separate options.
- **System status and processes** (macOS): chip, memory, disk, network, battery and thermal readings; processes are merged by app so you can see what is using CPU and memory; the menu bar can show CPU, memory, network and more. When the disk is nearly full, the status page says how much in caches and logs is safe to clean and cleans it there, after listing it for you to confirm. The System Data card breaks it down by containers and VM images, Xcode, AI tools and local models, app caches, app support, swap and local Time Machine snapshots; snapshot rows include the thinning command.
- **Keep Awake** (macOS / Windows): keep the system from sleeping for 1, 2 or 4 hours or indefinitely, from the menu bar or Settings; the remaining time is shown and it resumes automatically when the time is up.
- **Skills**: collects skill folders from `~/.agents`, Claude Code, Codex, Gemini CLI, OpenCode and others, and marks broken symlinks, duplicates and diverged copies.
- **CLI and MCP**: a headless CLI with `status`, `scan`, `ai scan`, `ai running`, `clean`, `mcp` and `version`; `clean` is a dry run unless confirmed and only cleans safe items; `cleanzo mcp` starts a stdio MCP server, and the repository ships a Cleanzo agent skill.
- **Chinese and English interfaces** that can follow the system; light, dark and system appearance.

## CLI and MCP

The headless CLI and the stdio MCP server ship in the same binary, for scripts and coding agents:

```sh
cleanzo status --json                   # CPU, memory, disk and Keep Awake state
cleanzo scan --json                     # junk, developer tools, containers and simulators
cleanzo ai scan --models --json         # AI tool sessions, caches and local models
cleanzo ai running --json               # open sessions, leftover processes and MCP servers
cleanzo clean --safe --dry-run --json   # a dry run by default: lists what would go
cleanzo clean --safe --yes --json       # after confirming, clean safe items only
cleanzo mcp                             # stdio MCP server
```

`clean` only previews unless it gets both `--safe` and `--yes`, and it only touches the default-checked caches and logs; personal files in Downloads, Desktop or Documents are out of its scope. See the [Cleanzo agent skill](skills/cleanzo/SKILL.md) for every flag and how to wire up the MCP server.

## Safety

Built-in cleanup only runs inside your home directory and your temporary directory (except for the cleanup commands Homebrew runs itself). User-added custom folders and custom AI model folders may also target non-system local fixed drives (Windows) or local writable `/Volumes/<disk>/<subdir>` and `/Users/Shared/<subdir>` (macOS), while still blocking drive/volume roots, system folders, other users' files, cloud sync folders, network/removable drives and symlinks/junctions, and only ever moving contents to the Trash or Recycle Bin. Home, `~/Library`, Documents, Desktop and other user folders are refused, as are Keychain, iCloud and other cloud sync folders, Mail, Messages, the Photos library and `~/.ssh`. Files in use, items whose usage can't be read, and running apps are skipped; anything moved to the Trash can be recovered.

## Development

You need Go (version in `go.mod`) and Bun (version in `.bun-version`).

```sh
bun install --frozen-lockfile
bun run dev        # development mode with hot reload
```

Checks (the same ones CI runs):

```sh
test -z "$(gofmt -l .)" && go vet ./...
go test -race -count=1 ./...
bun run typecheck
bun run test:web
bun run build:web
```

`bun run build` signs and notarizes, so it needs the Developer ID certificate in `mygo.config.ts` and only works on a machine that has it; without the certificate, `bun run build -- -sign=- -skip-notarize` builds a copy for your own Mac. On Windows use `bun run build:windows`. The icon comes from `public/favicon.svg`; run `bun run generate:icon` after changing it.

## Documents

- [CHANGELOG](CHANGELOG.md): the changes in each version
- [Release steps](docs/RELEASING.md): signing, notarization and publishing
- [Windows test material](docs/qa/README.md): reports and screenshots from real machines

## Credits

- The idea of attributing processes to Claude Code sessions comes from [seshka](https://github.com/jigjoy-ai/seshka) (MIT).

## Support

If Cleanzo is useful to you, feel free to buy me a coffee — any amount is welcome.

<img src="https://cleanzo.echovic.com/assets/support/wechat.png" alt="WeChat Pay QR code" width="200">

Tips are voluntary gifts — they do not buy goods or services and do not unlock any features.

## License

[MIT](LICENSE)
