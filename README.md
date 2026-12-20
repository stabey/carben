# <img src="docs/logo.svg" width="44" align="center" alt=""> Carben

[简体中文](README.zh-CN.md) · [Quick start](#quick-start) · [Supported agents](#supported-agents) · [FAQ](#faq) · [Security](SECURITY.md) · [MIT](LICENSE)

**Search coding sessions across machines and pick up where you left off.** Carben builds a local index of conversations from Codex, Claude Code, omp, Antigravity CLI, CodeBuddy Code, WorkBuddy, Pi, Cursor, Qwen Code and OpenCode. Search and read them on macOS or Windows, including sessions from SSH hosts and local WSL distributions.

Remember investigating a slow query but forgot which agent you used? Search for `sqlite index`. The words can appear in different messages, including a question and the output of a command several turns later.

![Search results beside a SQLite query plan and a command to resume the session](docs/screenshots/reader-en.png)

The interface follows your system language. Choose **Settings → Language** (设置 → 语言) to switch between English and Simplified Chinese. Session text stays in its original language.

*All screenshots come from an isolated demo. Sessions, usernames, paths, hosts and usage figures are synthetic.*

## Quick start

1. Download the ZIP for your machine from [the latest release](https://github.com/stabey/carben/releases/latest). Check its SHA-256 digest against the accompanying `SHA256SUMS` file.
2. Extract the entire ZIP into a private, writable folder. Keep the app and `bin/` together.
3. **Carben indexes local conversations on first launch.** The index and node mirrors are unencrypted. By default they live in `data/` beside the portable app. To use a different location, set `CARBEN_DATA` to a private, writable directory before starting the app or CLI.
4. Open the app and let indexing finish. Choose **Browse all sessions** or search for a project, command or code snippet.

| Platform | Portable ZIP | Open |
| --- | --- | --- |
| macOS · Apple silicon | `carben-<version>-darwin-arm64.zip` | `Carben.app` |
| Windows · x64 | `carben-<version>-windows-amd64.zip` | `Carben.exe` |

If you set `CARBEN_DATA` in a terminal, fully quit Carben (including the tray) and launch the app from that same terminal. Double-clicking the app may skip the setting. Check **Settings → Local index and sources → Database** to confirm where the index was created.

### Opening Carben for the first time

Only proceed if you trust the download source and the ZIP’s SHA-256 matches `SHA256SUMS`. If your system reports malware or a damaged file, stop.

- **macOS** · Double-click `Carben.app` in the extracted folder. The app has an ad hoc signature and hasn’t been notarized by Apple. If macOS can’t verify the developer, dismiss the alert, then go to **System Settings → Privacy & Security**. Scroll down to **Security**, click **Open Anyway** next to Carben and confirm. This option is available for about an hour after the blocked attempt. [Apple’s guide](https://support.apple.com/en-us/102445)
- **Windows** · Double-click `Carben.exe` in the extracted folder. Carben requires the [WebView2 Runtime](https://developer.microsoft.com/en-us/microsoft-edge/webview2/). The executable is unsigned. If Microsoft Defender SmartScreen says “Windows protected your PC,” select **More info → Run anyway** if available. [Smart App Control](https://support.microsoft.com/en-us/windows/security/threat-malware-protection/smart-app-control-frequently-asked-questions) or your organization’s policies may block the app without offering this option. Leave security protections enabled.

## Search, read and resume

1. Press **⌘K** on macOS or **Ctrl+K** on Windows. Separate keywords with spaces and filter by agent, machine, model or project. Enable **Include sub-sessions** to see indexed subagent sessions.
2. Use **↑ / ↓** to switch sessions. Click a match to jump to that message. **Chat** folds consecutive tool calls into one line. Hover over a mark on the left to preview a prompt, then click to jump to it. **Steps** lists individual calls so you can inspect commands and outputs.
   In the reader, press **⌘F / Ctrl+F** to search the entire session, including messages that haven't loaded yet. Use **Enter** for the next matching message, **Shift+Enter** for the previous one and **Esc** to close.
3. Choose **Copy resume command**. Review the command and path before running it in **your local terminal**. Carben includes `ssh` or `wsl` when needed. The agent CLI, working directory and original session must still exist on the source machine. Carben never runs the command for you. For WorkBuddy and Cursor, copy the session ID and continue in the original app.

| Open a recent session from the home screen | Click a bar in **Stats** to see sessions for that period |
| --- | --- |
| ![Search home with recent sessions](docs/screenshots/home-en.png) | ![Token usage over time, grouped by agent](docs/screenshots/stats-en.png) |

Select a folder in **Sessions** to see a [project summary](docs/screenshots/project-summary-en.png) for that folder and its subfolders. Click the summary to open **Stats** with the same project, time range, agents, models and machines. Search keywords only affect the session list.

Use the project filter at the top of **Stats** to explore usage trends, activity and rankings. The [project usage ranking](docs/screenshots/projects-en.png) at the bottom lists each machine and folder separately. Click a row to see sessions in that exact folder. Session counts cover main sessions only. Token totals include sub-sessions.

Dollar amounts are estimates based on token counts and API rates. Subscriptions, discounts and models without pricing can make your actual bill different.

## Quick panel and other machines

| Menu bar or system tray | Add an SSH host |
| --- | --- |
| <img src="docs/screenshots/tray-en.png" width="326" alt="Quick search, daily usage and recent sessions in the tray"> | <img src="docs/screenshots/nodes-en.png" width="400" alt="File counts and agent selection on a simulated SSH host"> |

**Quick panel** · Click the 本 icon in the menu bar or system tray. Search and use **↑ / ↓** to select a session. Press **Enter** to copy its resume command (the session ID for WorkBuddy and Cursor), **⌘ / Ctrl + Enter** to open the reader, or **Shift + Enter** to continue the search in the main window.

**Add a node**

1. Open **Settings → Nodes**. Choose **Add node** on macOS, or **Add SSH** / **Add WSL** on Windows.
2. For SSH, enter a host alias from your SSH config or `user@host`. The screenshot uses the fictional address `demo@devbox.example`. Verify non-interactive login in your terminal first. For WSL, select an installed distribution.
3. Pick a unique name. Click **Check** to see file counts and sizes before copying. Select the agents to include, then click **Save and sync**.

Carben syncs at startup and every 15 minutes while running. Click **Sync** to refresh manually. You can search the local mirror while a node is offline. Removing the node deletes its local mirror and index entries. The originals stay on the source machine.

## Supported agents

| Agent | Default local session directories | Resume command |
| --- | --- | --- |
| Codex | `~/.codex/sessions/`, `~/.codex/archived_sessions/` | `codex resume <id>` |
| Claude Code | `~/.claude/projects/` | `claude --resume <id>` |
| [oh-my-pi](https://github.com/can1357/oh-my-pi) (omp) | `~/.omp/agent/sessions/`, `~/.omp/profiles/*/agent/sessions/` | `omp --resume <id>` |
| Antigravity CLI (agy) | `~/.gemini/antigravity-cli/brain/` | `agy --conversation <id>` |
| [CodeBuddy Code](https://www.codebuddy.ai/docs/cli/cli-reference) | `~/.codebuddy/projects/` | `codebuddy --resume <id>` |
| WorkBuddy (experimental) | `~/.workbuddy/projects/` | Search and read only. Copy the session ID in the app. |
| [Pi](https://github.com/earendil-works/pi) | `~/.pi/agent/sessions/` | `pi --session <id>` |
| [Qwen Code](https://qwenlm.github.io/qwen-code-docs/en/users/features/headless/) | `~/.qwen/projects/*/chats/` | `qwen --resume <id>` |
| Cursor | `~/.cursor/projects/*/agent-transcripts/` | Copy the session ID |
| [OpenCode](https://opencode.ai/docs/cli/commands) | `~/.local/share/opencode/opencode.db` (automatic on this machine) | `opencode --session <id>` |

`~` means your home directory (`%USERPROFILE%` on Windows). Carben honors `CODEX_HOME`, `CLAUDE_CONFIG_DIR` and `PI_CODING_AGENT_DIR` locally. Nodes use the default paths. Carben fills in the agent's own session ID for `<id>` when you copy a resume command.

CodeBuddy Code and WorkBuddy support project JSONL transcripts named by UUID. Carben skips file snapshots, external tool output and application databases. Carben does not generate a WorkBuddy resume command because the standalone CodeBuddy CLI uses a separate profile.

Cursor support covers main conversations saved as JSONL transcripts. Chats without those files are unavailable. Qwen Code needs chat recording enabled.

### OpenCode

**Local sessions appear automatically.** Carben opens the [OpenCode database](https://opencode.ai/docs/cli/providers/) read-only and checks for updates while running. It queries only sessions, messages and parts, skips credential tables and never copies the database. If you use a custom location, launch Carben with the same `XDG_DATA_HOME` or `OPENCODE_DB`.

SSH and WSL sync excludes the database. For those nodes or for local backups, you can export individual sessions to `~/.carben/opencode/` on the source machine. A local database entry takes precedence over an export with the same session ID.

<details>
<summary>Optional JSON export instructions</summary>

Run `opencode session list` and replace `ses_example` with a session ID. On OpenCode 1.x, use `opencode export` in place of `opencode session export`.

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

Keep the exported transcripts private. Restart Carben after creating the folder for the first time. Export again to the same filename to refresh a session. The resume command still needs the original session in OpenCode.

</details>

## Command line

Run these commands from the extracted Carben folder. In PowerShell, replace `./bin/carben` with `.\bin\carben.exe`.

```sh
./bin/carben index
./bin/carben search "sqlite index"
./bin/carben show 2
./bin/carben resume 2
```

- `index` scans local files and existing mirrors. Use `sync` to fetch changes from configured nodes.
- Replace `2` with the **local Carben ID** after `#` in a result. These IDs can change when the index is rebuilt.
- `show` previews messages. `resume` only prints the command. The bundled CLI and app share the same index.

## FAQ

**Why is a session missing?** Check the paths under **Settings → Local index and sources** and click **Rescan**. Clear filters, check whether you need **Include sub-sessions** and make sure any remote node has synced.

**Why does the SSH check fail?** Carben uses the system SSH client in batch mode and does not store SSH passwords. Verify the host's identity and set up key-based login or ssh-agent in your terminal. The remote POSIX environment needs `sh`, `find`, `xargs`, `stat`, `tar` and `gzip`.

**What if macOS blocks the app or reports a read-only folder?** Verify the download's origin and follow [Apple’s guidance](https://support.apple.com/en-us/102445), or build locally. For a read-only folder, extract the whole ZIP into a private, writable location or set `CARBEN_DATA` before launch.

## Data and privacy

Carben reads the original session files without modifying them. Local search and reading work offline. Adding a node copies session files and required metadata to this computer. Manually refreshing prices downloads public rates from [genai-prices](https://github.com/pydantic/genai-prices) and [models.dev](https://github.com/anomalyco/models.dev).

**The index contains conversation text. Mirrors contain copies of session files.** Share a fresh build ZIP. Use fictional examples in bug reports and keep your used app folder, database, real sessions and unredacted logs private. Check screenshots for usernames, paths, hostnames, session IDs, code and command output.

## Run from source

Install [Go](https://go.dev/dl/) 1.27.5 or later and [Bun](https://bun.sh/), then run these commands from the repository root.

```sh
bun install --frozen-lockfile
bun run dev
```

The development app and `go run ./cmd/carben` share a per-user directory by default. It is `~/Library/Application Support/Carben Dev/` on macOS and `%APPDATA%\Carben Dev` on Windows. You can override it with `CARBEN_DATA`.

Run `bun run build` to create a portable ZIP for the current platform in `build/`. On a Mac, use `bun run build:windows` for Windows x64. For contributions, see the [project conventions](AGENTS.md) and [design notes](docs/DESIGN.md), both in Chinese.

Before submitting changes, run `go test ./...`, `go vet ./...`, `bun run typecheck` and `bun run test`.

Carben is named after carbon paper and 本 (notebook). The project is [MIT licensed](LICENSE). See [third-party notices](THIRD_PARTY_NOTICES.txt) for bundled components, data and product names.
