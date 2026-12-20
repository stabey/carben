# <img src="docs/logo.svg" width="44" align="center" alt=""> Carben

[English](README.md) · [快速开始](#快速开始) · [支持的工具](#支持的工具) · [常见问题](#常见问题) · [安全报告](SECURITY.md) · [MIT](LICENSE)

**跨机器搜索编码会话，回到原来的项目继续工作。** Carben 把 Codex、Claude Code、omp、Antigravity CLI、CodeBuddy Code、WorkBuddy、Pi、Cursor、Qwen Code、OpenCode 的会话索引到本机。你可以在 macOS 或 Windows 上搜索、阅读，也可以接入 SSH 主机和本机 WSL 发行版。

还记得排查过一次慢查询，却忘了用的是哪个工具？搜索 `SQLite 索引`，即使两个词分别出现在提问和后面的终端输出里，也能找到那段会话。

![在搜索结果中查看 SQLite 查询计划、代码和恢复命令](docs/screenshots/reader.png)

界面默认跟随系统语言。可在「设置 → 语言」（Settings → Language）切换简体中文和英文，会话原文保持不变。

*所有截图均来自隔离的演示环境。会话、用户名、项目路径、节点和用量都是模拟数据。*

## 快速开始

1. 从[最新发布页](https://github.com/stabey/carben/releases/latest)下载对应平台的 ZIP，对照同页的 `SHA256SUMS` 核验文件。
2. 将整个 ZIP 解压到只有自己能访问、可写的文件夹，保留应用和 `bin/` 的相对位置。
3. **首次启动会自动索引本机会话。** 索引和节点镜像未经加密，默认保存在应用旁的 `data/`。如需更换位置，请在启动应用或 CLI 前，将 `CARBEN_DATA` 设为私有、可写的目录。
4. 打开应用，等待首次索引。点击「浏览全部会话」，或直接输入项目名、命令、代码片段搜索。

| 平台 | 便携包 | 打开 |
| --- | --- | --- |
| macOS · Apple 芯片 | `carben-<版本>-darwin-arm64.zip` | `Carben.app` |
| Windows · x64 | `carben-<版本>-windows-amd64.zip` | `Carben.exe` |

如果只在终端里临时设置了 `CARBEN_DATA`，请完全退出 Carben（包括托盘），再从同一个终端启动应用。双击打开可能不会继承该设置。可在「设置 → 本机索引与来源 → 索引库」核对实际路径。

### 首次打开 Carben

请先确认下载来源可信，且 ZIP 的 SHA-256 与 `SHA256SUMS` 一致。如果系统明确提示存在恶意软件或文件已损坏，请停止操作。

- **macOS** · 在解压后的文件夹中双击 `Carben.app`。应用使用临时签名，未经 Apple 公证。如果系统提示无法验证开发者，先关闭提示，再打开「系统设置 → 隐私与安全」，向下滚动到「安全性」，在 Carben 旁点击「打开」，再选择「仍要打开」。该选项通常在尝试打开后的一小时内可用。[Apple 官方说明](https://support.apple.com/zh-cn/guide/mac-help/mh40616/mac)
- **Windows** · 在解压后的文件夹中双击 `Carben.exe`。应用需要 [WebView2 运行时](https://developer.microsoft.com/en-us/microsoft-edge/webview2/)，可执行文件未签名。如果 Microsoft Defender SmartScreen 提示「Windows 已保护你的电脑」，可点击「更多信息」，再选择「仍要运行」。如果没有此选项，可能是 [智能应用控制](https://support.microsoft.com/zh-cn/windows/security/threat-malware-protection/smart-app-control-frequently-asked-questions)或组织策略阻止了运行。请保留系统安全防护。

## 搜索、阅读和恢复

1. 按 **⌘K**（macOS）或 **Ctrl+K**（Windows）聚焦搜索框。用空格分隔关键词，再按工具、机器、模型或项目筛选。需要查看子会话时，打开「包括子会话」。
2. 用 **↑ / ↓** 切换会话，点击命中片段跳到原文。「对话」把连续的工具调用折成一行。悬停在左侧短线上可预览一次提问，点击即可跳转。「步骤」逐项列出工具调用，方便展开查看命令和输出。
   在阅读器里按 **⌘F / Ctrl+F** 搜索整个会话，包括还未载入的消息。按 **Enter** 查看下一条匹配消息，**Shift+Enter** 查看上一条，**Esc** 关闭查找。
3. 点击「复制恢复命令」，检查命令和路径后，在**本机终端**执行。SSH 或 WSL 会话的命令已包含 `ssh` 或 `wsl`。原机器上仍需保留对应的 CLI、工作目录和会话文件。Carben 从不自动执行恢复命令。WorkBuddy 和 Cursor 可复制会话 ID，请回到原应用继续。

| 从首页打开最近会话 | 在「统计」中点击柱子回看对应时段的会话 |
| --- | --- |
| ![搜索首页与最近会话](docs/screenshots/home.png) | ![按工具分组的用量趋势](docs/screenshots/stats.png) |

在会话页选中目录，列表顶部的[项目摘要](docs/screenshots/project-summary.png)会显示该目录及子目录的会话数、提问数、Token 用量、估算费用和工具占比。点击摘要进入统计页，保留项目、时间、工具、模型和机器筛选。关键词只筛选会话列表。

在统计页顶部选择项目，可查看该项目的用量趋势、活跃热力图和各项排行。底部的[项目用量排行](docs/screenshots/projects.png)按机器和完整路径分别计数。点击一行只查看该目录的会话。会话数只计主会话，Token 用量包含子会话。

统计页根据 Token 用量和 API 单价估算美元费用。订阅、折扣和未匹配的模型都可能使估算与账单不同。

## 快捷面板与多机器同步

| 菜单栏或系统托盘 | 添加 SSH 节点 |
| --- | --- |
| <img src="docs/screenshots/tray.png" width="326" alt="托盘面板中的搜索框、今日用量和最近会话"> | <img src="docs/screenshots/nodes.png" width="400" alt="模拟节点检查结果和可选的工具"> |

**快捷面板** · 点击菜单栏或系统托盘的「本」字图标，输入关键词后用 **↑ / ↓** 选择。按 **Enter** 复制恢复命令（WorkBuddy 和 Cursor 复制会话 ID），按 **⌘ / Ctrl + Enter** 打开阅读器，按 **Shift + Enter** 将搜索带到主窗口。

**添加节点**

1. 打开「设置 → 节点」。macOS 点「添加节点」，Windows 点「添加 SSH」或「添加 WSL」。
2. SSH 可填写本机 SSH 配置中的别名或 `user@host`。截图里的 `demo@devbox.example` 仅作演示。先在终端确认能免交互登录。WSL 则选择本机已安装的发行版。
3. 填写一个未使用的名称。点「检查」查看文件数量和大小，此时还不会复制会话。勾选需要的工具，再点「保存并同步」。

应用会在启动时和运行期间每隔 15 分钟同步，也可以手动点击「同步」。节点离线后仍可搜索已同步的会话。移除节点会删除本地镜像和对应索引，节点上的原始文件保持不变。

## 支持的工具

| 工具 | 本机默认会话目录 | 恢复命令 |
| --- | --- | --- |
| Codex | `~/.codex/sessions/`、`~/.codex/archived_sessions/` | `codex resume <id>` |
| Claude Code | `~/.claude/projects/` | `claude --resume <id>` |
| [oh-my-pi](https://github.com/can1357/oh-my-pi)（omp） | `~/.omp/agent/sessions/`、`~/.omp/profiles/*/agent/sessions/` | `omp --resume <id>` |
| Antigravity CLI（agy） | `~/.gemini/antigravity-cli/brain/` | `agy --conversation <id>` |
| [CodeBuddy Code](https://www.codebuddy.ai/docs/cli/cli-reference) | `~/.codebuddy/projects/` | `codebuddy --resume <id>` |
| WorkBuddy（实验性） | `~/.workbuddy/projects/` | 支持搜索、阅读和复制会话 ID |
| [Pi](https://github.com/earendil-works/pi) | `~/.pi/agent/sessions/` | `pi --session <id>` |
| [Qwen Code](https://qwenlm.github.io/qwen-code-docs/en/users/features/headless/) | `~/.qwen/projects/*/chats/` | `qwen --resume <id>` |
| Cursor | `~/.cursor/projects/*/agent-transcripts/` | 复制会话 ID |
| [OpenCode](https://opencode.ai/docs/cli/commands) | `~/.local/share/opencode/opencode.db`（本机自动读取） | `opencode --session <id>` |

`~` 代表用户主目录，Windows 上对应 `%USERPROFILE%`。本机也识别 `CODEX_HOME`、`CLAUDE_CONFIG_DIR` 和 `PI_CODING_AGENT_DIR`，节点按默认位置查找。表中的 `<id>` 是工具自己的会话 ID，复制恢复命令时会自动填入。

CodeBuddy Code 和 WorkBuddy 支持项目目录下以 UUID 命名的 JSONL 会话，跳过文件快照、外置工具输出和应用数据库。WorkBuddy 的数据目录与独立的 CodeBuddy CLI 不同，因此不生成恢复命令。

Cursor 只读取编辑器写出的 JSONL 主会话。没有生成此类文件的聊天不会出现。Qwen Code 需要启用会话记录。

### OpenCode

**本机无需导出。** Carben 以只读方式打开 [OpenCode 数据库](https://opencode.ai/docs/cli/providers/)，只查询会话、消息和消息片段，不查询凭据表，也不复制整库。运行期间自动检查更新。使用自定义路径时，启动 Carben 的环境需要包含相同的 `XDG_DATA_HOME` 或 `OPENCODE_DB`。

SSH 和 WSL 节点不会传输数据库。要同步这些节点上的会话，或在本机使用 JSON 备份，可将会话导出到对应机器的 `~/.carben/opencode/`。本机出现相同 ID 时优先读取数据库。

<details>
<summary>可选的 JSON 导出步骤</summary>

用 `opencode session list` 找到要导出的 ID，将下方的 `ses_example` 换成该 ID。OpenCode 1.x 请将 `opencode session export` 换成 `opencode export`。

**macOS / Linux**

```sh
id=ses_example
mkdir -p "$HOME/.carben/opencode"
opencode session export "$id" > "$HOME/.carben/opencode/$id.json"
```

**Windows PowerShell**

```powershell
$id = "ses_example"
$dir = Join-Path $HOME ".carben\opencode"
New-Item -ItemType Directory -Force -Path $dir | Out-Null
[Console]::OutputEncoding = [Text.Encoding]::UTF8
opencode session export $id | Set-Content -Encoding UTF8 (Join-Path $dir "$id.json")
```

导出文件含会话正文，请保存在私人目录。首次创建目录后重新打开 Carben。会话有更新时，重新导出到同名文件。恢复命令仍需要 OpenCode 里的原会话。

</details>

## 命令行

在解压后的 Carben 文件夹中执行。PowerShell 下将 `./bin/carben` 换为 `.\bin\carben.exe`。

```sh
./bin/carben index
./bin/carben search "SQLite 索引"
./bin/carben show 2
./bin/carben resume 2
```

- `index` 扫描本地文件和已有镜像。用 `sync` 从已配置的节点拉取更新。
- 把 `2` 换成搜索结果中 `#` 后的 **Carben 本地编号**。索引重建后，编号可能变化。
- `show` 预览消息，`resume` 只打印恢复命令。便携包中的 CLI 和应用共用索引。

## 常见问题

**为什么找不到会话？** 在「设置 → 本机索引与来源」核对来源目录，点「重新扫描」。清除筛选条件，检查是否需要打开「包括子会话」。如果来自另一台机器，先确认对应节点已同步。

**SSH 检查失败怎么办？** Carben 使用系统 SSH 客户端的批处理模式，不保存 SSH 密码。先在终端验证主机身份并配置密钥或 ssh-agent，再确认远端 POSIX 环境能运行 `sh`、`find`、`xargs`、`stat`、`tar` 和 `gzip`。

**macOS 拦截应用或提示目录只读怎么办？** 先确认下载来源可信，再参阅 [Apple 的说明](https://support.apple.com/zh-cn/102445)，也可以从源码构建。若目录只读，请完整解压到私有可写目录，或在启动前指定 `CARBEN_DATA`。

## 数据与隐私

Carben 只读原始会话文件，本机搜索和阅读可以离线使用。添加节点后会把会话文件和必要的元数据复制到本机。手动更新价格时会从 [genai-prices](https://github.com/pydantic/genai-prices) 和 [models.dev](https://github.com/anomalyco/models.dev) 下载公开价目表。

**索引含有对话正文，镜像包含会话文件副本。** 分享应用请使用新构建的 ZIP。反馈问题请用虚构数据，勿上传用过的应用文件夹、数据库、真实会话或未脱敏日志。截图前检查用户名、路径、主机名、会话 ID、代码和命令输出。

## 从源码运行

安装 [Go](https://go.dev/dl/) 1.27.5 或更高版本和 [Bun](https://bun.sh/)，在仓库根目录运行以下命令。

```sh
bun install --frozen-lockfile
bun run dev
```

开发版和 `go run ./cmd/carben` 默认共用当前用户的数据目录，macOS 为 `~/Library/Application Support/Carben Dev/`，Windows 为 `%APPDATA%\Carben Dev`。同样可以用 `CARBEN_DATA` 覆盖。

运行 `bun run build` 在 `build/` 下生成当前平台的便携包。在 Mac 上可以用 `bun run build:windows` 构建 Windows x64 包。参与开发请先阅读[开发约定](AGENTS.md)和[设计文档](docs/DESIGN.md)。

提交前运行 `go test ./...`、`go vet ./...`、`bun run typecheck` 和 `bun run test`。

Carben 的名字取自「复写本」，由 Carbon（复写纸）和「本」组成。项目采用 [MIT 许可](LICENSE)。依赖、数据和产品名称见[第三方声明](THIRD_PARTY_NOTICES.txt)。
