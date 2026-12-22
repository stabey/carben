# Carben 设计

Carben 是一个桌面客户端：把几台机器上各个编码 agent（omp、agy、Codex、Claude Code、CodeBuddy Code、WorkBuddy、Pi、OpenCode、Cursor、Qwen Code）的会话汇总到一处，用来搜索、阅读，再复制恢复命令回到原来的会话继续。

名字取“复写本”的意思：Carbon（复写纸）加“本”。agent 照常写它的会话，Carben 在旁边留一份能随时翻查的副本，不动原件。

应用图标用两张米白纸夹着黑色复写纸，右下卷角露出「本」字的朱红短横副本。搜索首页、托盘面板和 README 共用 `docs/logo.svg`，打包用的 `resources/icon.png` 由它渲染为 1024 × 1024。系统菜单栏和任务栏只保留「本」字笔画，便于小尺寸辨认。

本文是唯一的设计文档，跟着代码一起改。只记录“现在是什么样、为什么”，不记过程。

## 1. 目标与非目标

目标：

- 用一个关键词，在所有机器、所有 agent 的会话里找到那次对话，看清上下文。
- 一眼看出会话属于哪台机器、哪个项目目录、哪个 agent。
- 复制一条命令就能回到原会话：本机直接执行，远端通过 `ssh -t`。
- macOS 和 Windows 都是一等平台；Linux 能跑，但不专门打磨。

非目标（至少第一版不做）：

- 在客户端里继续对话。恢复会话一律交给 agent 自己的 CLI。
- 修改、删除 agent 的会话文件。客户端对来源只读。
- 团队共享和云同步。

## 2. 架构

```
┌──────────── 桌面应用（单个 Go 程序，mygo） ────────────┐
│  前端 React + TS（系统 WebView：WKWebView / WebView2）  │
│        │  生成的 TS 客户端（src/mygo.ts）                │
│  internal/app：Library、Nodes、Desktop service，托盘，监听│
│        │                                                │
│  indexer ── agents/{omp,agy,codex,claude} ── store       │
│     ↑                                       (SQLite)    │
│  sources：本机目录 + 各节点的镜像目录                      │
│     ↑                                                   │
│  nodesync：ssh + find + tar，把远端会话复制到镜像目录      │
└─────────────────────────────────────────────────────────┘
```

- 后端是纯 Go，不用 cgo；SQLite 用 `modernc.org/sqlite`。所以从一台 Mac 就能编出 macOS、Windows、Linux 三个平台的包。
- 桌面壳用 mygo `v1.0.0-beta.13`。CLI 作为 Go tool 固定在 `go.mod` 里，用 `go tool mygo` 调用。npm 上的 `mygo-cli` 只发到 beta.10，所以不用它；配置写在 `mygo.json`。
- 前端通过三个 service 调 Go：`Library`（列表、搜索、阅读、恢复命令、来源列表）、`Nodes`（节点的增删、检查、同步）和 `Desktop`（系统托盘、主窗口唤醒跳转、关闭到托盘偏好和退出）。打开数据库和挂接窗口都是包函数（`app.Open`、`app.SetupDesktop`），不是 service 的方法，页面调不到。事件有五个：`index:progress`（索引进度）、`index:updated`（一次索引结束，带最新状态）、`library:changed`（索引内容变了，前端重新拉列表）、`nodes:changed`（节点和同步进度）和 `app:navigate`（从托盘跳转到主窗口指定页面或会话）。托盘图标由 `internal/trayicon` 用纯 Go 绘制。
- `cmd/carben` 是无界面的命令行：`index`、`search`、`show`、`resume`、`sources`，以及节点相关的 `nodes`、`node add`、`node rm`、`probe`、`sync`。它和桌面应用共用同一套代码（节点操作在 `internal/nodes`），默认也用同一个数据目录（见第 3 节），用来调试，也方便在 Linux 服务器上直接用。
- 带 `e2e` 构建标签时链接 mygo 的 automation 插件，可以从命令行驱动界面、截图；正式构建不含它。

## 3. 数据模型

Carben 以便携包发布：一个 `Carben` 文件夹，里面是应用（macOS 的 `Carben.app`，Windows 的 `Carben.exe`，Linux 的 `carben`）、命令行 `bin/carben`、`README.txt`、`LICENSE` 和 `THIRD_PARTY_NOTICES.txt`。应用第一次运行时在旁边建 `data/`，存放索引、设置、日志和镜像；`bin/carben` 打包时记下了自己在包里的位置，读同一个 `data/`。环境变量 `CARBEN_DATA` 可以指定别的目录。

- 应用启动前把 mygo 的 userData、cache、logs 都指到 `data/`，所以窗口位置、`crash.log` 也在这里；Windows 上用 `WEBVIEW2_USER_DATA_FOLDER` 把 WebView2 的存储放到 `data/WebView2/`。
- macOS 的 WKWebView 总是把网页存储放在 `~/Library/WebKit/<identifier>/` 和 `~/Library/Caches/<identifier>/`，应用改不了。页面只在 localStorage 里存几个视图设置（列表/阅读布局、当前页、统计范围），丢了也只是回到默认。
- `data/` 不能写时（macOS 从下载直接打开的应用会被放到只读的临时位置运行，App Translocation），应用弹窗说明怎么处理，然后退出。
- 开发时 `mygo dev` 的应用叫 “Carben Dev”，用 mygo 默认的用户目录（macOS `~/Library/Application Support/Carben Dev/`，Windows `%APPDATA%\Carben Dev\`）；从源码运行的 `cmd/carben` 也读这里。

`data/` 里有：

- `carben.db`：索引。随时可以删掉重建，来源文件才是真相。大小取决于会话正文、重复上下文比例和全文索引。
- `config.json`：用户设置，包含节点列表 `{nodes: [{name, ssh, wsl, agents}]}`（`ssh` 和 `wsl` 二选一）、自定义模型单价覆盖 `prices: [{model, input, cacheRead, cacheWrite, output}]`（USD / 1M tokens）以及 `closeToTray`（关闭主窗口时是否留在托盘，默认开启）。它不放进数据库，因为数据库会整库重建。
- `prices.json`：手动从上游（`genai-prices` + `models.dev`）更新后缓存的模型价格表；缺失时使用程序内嵌的离线基准快照。
- `mirrors/<节点>/`：节点的镜像，见第 7 节。
- `logs/carben.log`：应用的日志，超过 1 MB 时下次启动改名为 `carben.old.log` 重新开始。日志只记路径、数量和错误，不记会话内容。

```
sources   (id, host, agent, root, label, enabled)
          host = "local" 或节点名；root 是本机路径（节点的来源是镜像目录）
files     (id, source_id, rel_path, size, mtime_ns, parsed_bytes, head_len,
           head_hash, tail_hash, checkpoint, indexed_at, error)
sessions  (id, uid UNIQUE, file_id, host, agent, native_id, title, workspace,
           started_at, updated_at, message_count, user_turns, tool_calls,
           model, tokens_in, tokens_out, parent_id, subagent)
          uid = host/agent/native_id；parent_id 是 agent 自己的会话 id
messages  (id, session_id, seq, role, kind, tool_name, call_id, text, context_id, ts, truncated)
contexts  (id, digest UNIQUE, body)  多条消息共用的注入上下文
sessions_fts (terms)   FTS5，contentless，索引会话标题、目录、agent、机器和模型
messages_fts (terms)   FTS5，contentless，见第 5 节
activity  (session_id, hour, model, tier, turns, calls, input, cache_read, cache_write, output)
          每个会话每个小时每个模型每个服务档位一行：用户消息数、工具调用数和 token；hour 是 UTC 整点的 Unix 秒，tier 为空、fast、ultrafast 或 flex
tool_activity (session_id, hour, model, category, tool, calls)
          每个会话每个小时每个模型每个工具一行：归类后的工具动作和调用次数
```

- `role`：`user`、`assistant`、`tool`、`thinking`、`context`。
- `kind`：`text`、`tool_call`、`tool_result`、`image`、`error`、`summary`。
- `subagent` 非空表示这个会话是 agent 自己开的（子 agent、自动审查），值是它的角色名。
- `call_id` 把工具结果连到它的调用，在一个会话里唯一。Claude、Codex、omp 用记录里自带的调用 id；agy 的结果没有 id，按顺序跟在调用后面，解析器按出现顺序给调用编号再配上。
- `tokens_in` 是全部输入（含缓存读写），`tokens_out` 是输出。各个 agent 按时间记录用量。Claude、omp 和 Pi 在助手消息上记录（Claude 按 `message.id` 只算一次），CodeBuddy Code 和 WorkBuddy 读取助手消息或工具调用中的 `message.usage`，agy 在 `PLANNER_RESPONSE` 和 `CHECKPOINT` 上，Codex 在 `token_count` 事件上。Codex 报的是累计值，偶尔重复，解析器取相邻两次的差；它的 `input_tokens` 已含缓存命中的部分，要减掉。解析器把用量连同时间交给 `Session.Use`，按小时累加。
- `activity` 在写库时从消息和用量算出来，统计页（第 9 节）和按时间、按模型筛选会话都用它。会话列表的时间筛选是“这段时间里有活动”，所以跨几天的会话在每一天都能找到；写库和查询前会规范化工作目录路径（Windows 盘符大写并统一反斜杠，去掉末尾多余分隔符），避免不同 agent 写出 `c:/...` 和 `C:\...` 分成两个目录。
- 删除文件会级联删除会话、消息和活动，触发器 `sessions_ad`、`messages_ad` 同步删掉全文索引里的行。
- 不做迁移。表结构变了，或者解析器对同样的文件给出不同结果，就把 `store.schemaVersion` 加一；下次打开时删除旧表、重建表结构，趁空库执行 `VACUUM` 释放旧页，再从本机来源和节点镜像重新索引。

## 4. 索引

- **本机增量追加，异常回退整文件重解析。** 文件的大小和修改时间都没变就跳过。对实现了 `TailParser` 的本机未压缩 JSONL 会话文件，库里记住已解析到的字节偏移（`parsed_bytes`）、首行与尾窗的 SHA-256 校验以及压缩后的轻量解析检查点；文件继续追加时只需校验首尾 4 KB 并从上次偏移处解析新增完整行，只向 `messages` 和 `messages_fts` 追加新消息、原地更新会话元数据与活动汇总（`omp` 的尾窗校验排除单独校验的首行，短文件原地改写定长标题时也能保留会话 ID，正文校验不符仍回退重解析）。文件被缩短、中间改写、会话 ID 变化或镜像的 `.jsonl.gz` 变化时，自动回退到从头整文件重解析。
- **按会话建立索引。** OpenCode 本机数据库中的每条会话对应一个虚拟文件，按消息和片段总数、最近更新时间判断是否需要重读。只有成功完成扫描后，才清理库中已删除的会话。Claude Code 的 resume 会先抄一份旧会话的记录，再用新的 sessionId 继续写：整个文件算一个会话，id 取文件里最后一个 sessionId，旧的记为 `parent_id`。
- 多个 goroutine 并行解析（大文件先开始），单个 goroutine 写库，并行数不超过待解析文件数。每 20 个文件或 16 MB 一个事务，写完一批就释放这批对解析结果的引用；SQLite 连接池限制为最多 2 条连接、2 MB 页缓存与 4 MB WAL 上限，大批量索引或后台待机时主动收缩页缓存并释放解析旁路缓存。
- **截断规则**（控制库的大小）：
  - 用户、助手和思考的正文：最多保存 256 KB。
  - 工具调用参数、工具输出、注入的上下文：最多保存 16 KB，工具文本全部进入全文索引。被截断的消息标记 `truncated`。
  - 超长的工具调用参数是 JSON 对象时，只缩短里面过长的字符串（每个最多几 KB），所有字段都留着，JSON 仍然合法。这样一个写了大文件的调用还看得到它写的路径。
  - JSONL 中单行超过 8 MB 的记录只看开头 4 KB 来识别类型，不解析内容（Codex 的 `world_state`、`compacted` 这类快照）。
- **压缩**：256 字节以上的消息正文用 deflate 压缩后存成 BLOB（省不到一成的照存原文），读会话和显示搜索片段时才解压；全文索引不压缩，搜索不受影响。截断、压缩和切分索引词都在并行的解析 worker 里做，写库只剩插入。
- **注入的上下文**（`AGENTS.md`、环境信息、系统提示、以标签开头的自动消息）存为 `role=context`，不进全文索引，否则每个会话都会命中。截断后达到 256 字节的上下文按 SHA-256 去重，正文保存在 `contexts`，消息只存引用和各自的截断标记。删除最后一个引用时，触发器在同一事务里清掉正文。
- **标题**：优先用 agent 自己记录的标题；没有的话用第一条用户输入的第一行；会话是自动化触发的（定时任务、唤醒）就用第一条上下文。标题里的标签一律去掉，最长 80 字。
- **子会话**：Codex 的 `session_meta.source.subagent` 和 agy 的 `parent_conversation_id` 标出子会话。列表、搜索和左栏计数默认不含子会话，左栏可以打开。
- 应用启动后，等窗口的页面就绪（mygo 的 `OnReadyToShow`，最多等 15 秒）才开始索引、监听和节点同步；在此之前页面照样能读库里已有的会话。
- 应用开着时用 mygo 的 `WatchFiles` 监听每个来源目录（`HintsOnly`，只告诉哪个子目录变了；`agy` 直接监听 `brain/` 以避开根目录旁路库写入噪声），变化停下 1 秒后仅对变更来源和子目录做定向增量索引，两次之间至少隔 5 秒（手动“刷新”不受限）；监听失败的目录每分钟扫一次。窗口不可见时页面暂缓刷新，恢复可见时合并拉取一次。

## 5. 搜索

FTS5 用 `unicode61` 分词，但写入索引前先在 Go 里做一次预处理：

- 中日韩字符连续的一段，拆成重叠的两字词并保留末尾单字：`建立索引` → `建立 立索 索引 引`（既保持两字词短语连续性，也让位于词尾的单字可被前缀匹配）。
- 英文、代码、路径保留原词由 `unicode61` 按词切分（`_` 算作词的一部分，完整 `snake_case` 和 `camelCase` 原词仍在），同时为含下划线或驼峰的复合标识符额外追加拆出的子词（如 `SyncEngine` → `SyncEngine Sync Engine`、`cache_read_tokens` → `cache_read_tokens cache read tokens`），搜内层词也能命中。不含中日韩字符且无复合标识符的文本直接复用原字符串。

查询按空白以及中日韩/非中日韩边界拆成多个子句（最多 8 个）：

- 所有非中日韩词一律加前缀匹配（`win 滚动条` 与 `滚动条 win` 均可命中 `Windows`）。
- 1 个汉字做前缀查询；2–3 个汉字做两字词短语查询；4 个及以上连续汉字（未打空格的复合词，如 `侧边栏滚动条`、`添加节点`）同时允许在任意两字以上词边界拆成两端命中。
- **会话级多关键词匹配**：每个子句同时检索会话元数据（`sessions_fts`：标题、目录、agent、机器、模型）和消息正文（`messages_fts`），多个关键词在**同一会话内**分别命中即可召回（不必挤在同一条消息里）；3 个及以上关键词全命中为空时，自动降级召回命中至少 N-1 个关键词的会话。

命中片段和高亮位置在 Go 里根据原文计算（UTF-16 偏移，前端可以直接切字符串），不依赖 FTS5 的 `snippet()`。扫描原文时只保留开头和匹配所需的上下文，找到首个命中并读够片段后就停止；重叠的二字词高亮会合并成连续范围。

不用 `trigram` 分词器的原因：它要求每个词至少三个字符，而中文常用词多是两个字。

可以按 agent、模型、机器、项目目录（含子目录）、时间范围筛选。目录匹配完整路径或用 `/`、`\` 分隔的子目录。搜索在一个读事务里完成：先按命中子句数、会话最近活动时间、会话 id 倒序选出展示上限内的会话；每个会话最多取 3 个片段，优先选命中更多子句以及覆盖不同关键词的消息（同级按用户、助手、思考、工具排序），再批量读取会话与正文并按消息顺序显示；仅命中元数据的会话也会列出。

## 6. Agent 适配

每个 agent 一个包，放在 `internal/agents/<name>/`，实现 `internal/agent` 里的接口；`internal/agents` 是注册表。

```go
type Agent interface {
    Name() string                    // "claude"
    Display() string                 // "Claude Code"
    DefaultRoots(env Env) []string   // 本机默认目录
    Descend(relDir string) bool      // 扫描时进不进这个子目录
    Match(rel string) bool           // 哪些文件是会话文件（相对路径，用 /）
    Parse(f File, r io.Reader) ([]model.Session, error)
    Resume(nativeID string) []string // 例如 ["claude", "--resume", id]
    Remote() Remote                  // 在别的机器上要复制哪些文件，见第 7 节
}
```

| agent | 默认目录 | 会话文件 | 会话 id / 工作目录 / 标题 | 恢复命令 |
|---|---|---|---|---|
| omp | `~/.omp/agent/sessions`、`~/.omp/profiles/*/agent/sessions` | 每个 `--…--` 目录下第一层的 `*_*.jsonl`（同名的旁路目录里是子 agent 和 bash 日志，不读） | `session` 记录的 `id`、`cwd`；标题取第 1 行 `title`，没有就取最后一条 `title_change` | `omp --resume <id>` |
| agy | `~/.gemini/antigravity-cli` | `brain/*/.system_generated/logs/transcript_full.jsonl` | brain 目录名；标题、工作目录、父会话取自 `conversation_summaries.db`，工作目录缺了再查 `history.jsonl` | `agy --conversation <id>` |
| Codex | `$CODEX_HOME` 或 `~/.codex` 下的 `sessions`、`archived_sessions` | `**/rollout-*.jsonl` | `session_meta` 的 `id`、`cwd`；标题取 `session_index.jsonl` 里最后一条 `thread_name` | `codex resume <id>` |
| Claude Code | `$CLAUDE_CONFIG_DIR` 或 `~/.claude` 下的 `projects` | `*/*.jsonl`（`subagents/` 不读，`isSidechain` 记录跳过） | 文件名 / 最后一个 `sessionId`、`cwd`；标题取最后一条 `custom-title` | `claude --resume <id>` |
| CodeBuddy Code | `~/.codebuddy/projects` | `<项目>/<uuid>.jsonl` | 文件名、`cwd`、首条用户消息 | `codebuddy --resume <id>` |
| WorkBuddy | `~/.workbuddy/projects` | `<项目>/<uuid>.jsonl` | 文件名、`cwd`、首条用户消息 | 仅读取，界面可复制会话 ID |
| Pi | `~/.pi/agent/sessions`，可用 `PI_CODING_AGENT_DIR` 改变 `sessions` 的父目录 | 项目目录下的 `*_*.jsonl` | 复用 omp 的消息格式，`session_info.name` 提供标题 | `pi --session <id>` |
| OpenCode | 本机 `~/.local/share/opencode/opencode.db`，备用目录 `~/.carben/opencode` | SQLite 会话表或 `ses_*.json` | 会话 ID、工作目录、标题 | `opencode --session <id>` |
| Cursor | `~/.cursor/projects` | `<项目>/agent-transcripts/[<uuid>/]<uuid>.jsonl` | 文件名、显式 `cwd`、用户提问 | 复制会话 ID |
| Qwen Code | `~/.qwen/projects` | `<项目>/chats/<uuid>.jsonl` | 文件名、`cwd`、自定义标题或首条提问 | `qwen --resume <id>` |

- 本机 OpenCode 默认从 `$XDG_DATA_HOME/opencode/opencode.db` 读取，未指定时使用 `~/.local/share`。支持 `OPENCODE_DB` 绝对路径和相对 OpenCode 数据目录的文件名。每 5 秒检查主库及 WAL 的大小和修改时间，变化时触发该来源的增量索引。
- 使用 SQLite 只读连接，设置 `query_only` 并关闭 `trusted_schema`。先核对表类型，拒绝同名视图。v1 只查 `session`、`message`、`part`，v2 只查 `session_v2`、`session_message`、`session_part`。在同一读事务中列出会话并读取变化的内容。相同 ID 优先用 v2，其次用 v1，最后用本机 JSON。SSH 与 WSL 只同步 JSON 导出，不传输数据库及其附属文件。
- OpenCode 按消息读取导出的 JSON。兼容 v1 的 `info/parts` 和 v2 的 `type/text/content`，识别思考、工具参数和结果。按助手消息统计用量，不重复累加会话总计。重新导出后整文件重读。
- Cursor 共用 Claude Code 的文本和工具块解析逻辑。提取 `<user_query>`，优先使用记录时间，其次读取 `<timestamp>`，无时间的回复沿用该轮时间。整份记录没有时间时用文件修改时间排序，不从项目目录名猜工作路径。只读主会话，文件变化后整文件重读。
- Qwen Code 按行增量读取 `message.parts`，配对 `functionCall` 和 `functionResponse`，读取 `usageMetadata`、标题和父会话 ID。忽略快照和运行状态。Qwen 的 `run_shell_command` 计入命令，OpenCode 的 `oldString/newString` 显示为差异。
- CodeBuddy Code 与 WorkBuddy 共用 JSONL 解析器，识别 `message`、`reasoning`、`function_call`、`function_call_result`。同名 ID 按来源分别索引。忽略文件快照、外置工具输出和应用数据库。只统计记录中明确提供的用量，缓存读取已包含在输入总数中。
- Windows 上 `~` 是 `%USERPROFILE%`。各 agent 的记录类型和字段映射写在对应包的包注释里。
- agy 的用户输入是 `<USER_REQUEST>原话</USER_REQUEST>` 加一段 `<ADDITIONAL_METADATA>`：原话算用户消息，其余算上下文。
- agy 的 `conversation_summaries.db` 是 agy 正在用的 SQLite 库。先把它和 `-wal` 复制到临时目录再打开，保证对 agy 的文件只读。
- 标题这类放在旁路文件里的信息（Codex 的 `session_index.jsonl`、agy 的 summaries 库），只在会话文件本身变化、重新解析时才更新。
- 用量与费用：每个会话记输入、输出 token 的合计（输入含缓存读写），并在 `activity` 中按 `(hour, model, tier)` 拆分新输入、缓存读、缓存写和输出。解析器会提取日志中记录的服务档位（Claude `usage.speed` / `service_tier`、Codex `session_configured` / `thread_settings_applied` 的 `service_tier`、omp `serviceTier`/`speed`）。读取会话和统计时按 `internal/pricing`（支持历史调价 `start_date`、UTC 分时窗口与 `fast`/`flex` 变体单价）实时换算 USD 等效 API 费用与 Prompt 缓存净节省金额；未记录 `service_tier` 的旧版 Codex 日志及单次超长上下文阶梯加价按标准单价估算。来源没记录用量就留空，不估算。omp 的 `model_usage` 是后台用途（起标题等），不计入。

## 7. 多节点

节点是另一台机器（通过 ssh 连接），或者 Windows 上本机的一个 WSL 发行版（通过 `wsl.exe` 访问）。Carben 把它的会话文件复制到本机的镜像目录，再像本机来源一样索引。复制和索引分开，所以节点离线或 WSL 关闭时照样能搜索、阅读已经复制过来的会话。

- **添加节点**可以选择 ssh 目标（`~/.ssh/config` 里的 Host，或 `user@host`），在 Windows 上也可以直接选择本机已安装的 WSL 发行版（`wsl.exe --list --quiet` 自动发现，排除 Docker Desktop 内部发行版，也支持 `user@发行版`），再填名称和要复制的 agent（默认全部）。添加前可以先“检查”：只列出各 agent 的文件数和大小，不复制。命令行用 `wsl:<发行版>` 前缀指定 WSL 节点。
- **ssh**：一律加 `-o BatchMode=yes`，只走密钥和 ssh-agent；客户端不处理、不保存任何密码。连不上时（退出码 255）把 ssh 最后一行错误原样显示出来。Windows 用系统自带的 OpenSSH 客户端，启动时不弹控制台窗口。
- **WSL**：在 Windows 上通过 `wsl.exe -d <发行版> [-u <用户>] --cd ~ --exec sh -s`（不弹控制台窗口）直接执行同一套列文件与打包脚本；`wsl.exe` 自身输出（发行版列表和错误）带 `WSL_UTF8=1` 并兼容 UTF-16LE 解码。
- **远端脚本**：脚本通过 `ssh <目标> sh -s` 从标准输入交给 sh 执行，所以不管远端登录 shell 是 bash、zsh 还是 fish 都一样，也不存在两层引号。脚本只用 `find`、`xargs -0`、`stat`、`tar`、`gzip`，GNU、busybox 和 BSD（macOS）都能跑，所以节点也可以是一台 Mac。sh 执行完脚本后继续在标准输入上等，Carben 读到输出的结尾（列表的 `E` 行、gzip 流的校验尾）才关掉输入，让 sh 退出、连接关闭；写不出结尾的脚本（比如 gzip 失败）自己退出。
  1. **列文件**：按各 agent 的 `Remote()` 描述（目录、深度、文件名模式、额外文件），用 `find … -print0 | xargs -0 stat` 输出每个文件的大小、修改时间（秒）和路径。
  2. **比对**：和镜像的 `manifest.json`（上次复制时的大小和修改时间）比较，挑出新的和变了的文件。
  3. **复制**：`tar -c --null -T - | gzip -1` 打包这些文件，Go 边收边解，读到 gzip 的校验尾为止，每个文件先写临时文件再改名。tar 对途中消失或变长的文件会以非零状态退出，所以不看它的退出码。每批最多 2000 个文件或 256 MB，连接断了也保住已复制的部分。
  4. **删除**：远端已经没有的文件，以及不再复制的 agent 的文件，从镜像里删掉，空目录一起清掉。只有列表完整收到时才删除。
- **只复制该复制的**：列表里的每一行都要再用 agent 的 `Descend`、`Match` 或额外文件清单核对一遍，解包时也只接受这次请求过的路径，并检查路径不会跳出镜像（不能是绝对路径、不能含 `..`、Windows 上不能含盘符、流名和保留名）。远端返回什么都没法让 Carben 复制凭据文件，或写到镜像目录外面。
- **镜像目录**：`mirrors/<节点>/home/` 照远端家目录的布局存放，所以解析器在镜像里读到的结构和在远端一样（Codex 的 `session_index.jsonl`、agy 的 summaries 库都在原位）。会话文件用 gzip 存，文件名加 `.gz`，一般压到三到五分之一（内嵌截图的 base64 压不动）；索引器在节点来源里把 `x.jsonl.gz` 当作 `x.jsonl`，边解压边解析。解析器按路径直接读的元数据文件照原样存。以前没压缩的副本在下次同步时就地压缩，不重新复制。它注册成 `host=<节点>` 的来源。远端的 `$CODEX_HOME`、`$CLAUDE_CONFIG_DIR` 不读，按默认位置找。
- **何时同步**：应用启动、窗口页面就绪后同步一次，之后每 15 分钟一次，也可以手动点“同步”。复制完有变化才触发增量索引。镜像目录不监听，因为它只会被同步改动。
- **移除节点**会删掉它的镜像、来源和索引里它的会话。启动时，配置里已经没有的节点留下的来源也会被清掉。

## 8. 恢复会话

恢复命令由模板和已索引的元数据（会话 id、工作目录、机器）拼出来，从不使用会话正文里的任何文本。拼装在 `internal/resume`。

- 本机：sh 为 `cd '<目录>' && omp --resume <id>`；PowerShell 为 `Set-Location -LiteralPath '<目录>'; omp --resume <id>`。
- 远端：`ssh -t <别名> '<远端命令>'`，远端统一当作 POSIX shell，外层按本机的 shell 再引一次。
- 本机 WSL：`wsl -d <发行版> [-u <用户>] --cd <目录> -- <命令>`（无工作目录时用 `--cd '~'`），参数按 POSIX 与外层 shell 依次转义。
- 只含安全字符的参数不加引号；其余 sh 用单引号（`'` 写成 `'\''`），PowerShell 用单引号（`'` 写成 `''`，弯引号同理）。单元测试覆盖空格、引号、中文和分号。
- 外层命令按当前运行 Carben 的本机平台自动选择（Windows 用 PowerShell，其他平台用 sh），SSH 远端和 WSL 内部命令始终使用 POSIX sh，界面无需手动切换。
- 阅读器和托盘只复制命令，不自动执行。Cursor 和 WorkBuddy 复制会话 ID，命令行请求恢复时说明限制。

## 9. 界面

主窗口、托盘面板和原生菜单支持简体中文和英文。默认跟随系统，未匹配时使用英文。设置页右上角可切换语言或恢复跟随系统。mygo 保存语言偏好并通知各窗口刷新。前端文案集中在 `src/i18n.ts`，会话原文、路径、命令和搜索条件保持原样。

窗口顶部是一条统一的顶栏（可拖拽移动窗口）：左侧为品牌名 `Carben`，中间切换“会话”、“统计”、“设置”三页，右侧平时留白，仅在后台索引超过 0.8 秒、节点同步中或索引出错时显示状态胶囊（手动重新扫描与同步集中在设置页和托盘菜单）。Windows 上窗口采用无边框隐藏标题栏（`TitleBarHidden` + `HideWindowButtons`，保留系统阴影、圆角和含顶边在内的缩放边缘），由顶栏最右侧自绘最小化、最大化/还原、关闭按钮；macOS 上采用 `TitleBarHidden` 并设置 `TrafficLightPosition`，让系统交通灯与顶栏精确居中对齐。

会话页默认以居中的**搜索首页**打开：显示搜索框、“浏览全部会话”入口、各 agent 快捷过滤芯片和最近活跃的 5 条会话；输入关键词搜索、点选 agent 或最近会话、点“浏览全部会话”，或从统计页/托盘跳转过来时，平滑过渡到三栏工作区（保持同一个搜索框挂载不中断输入法组词），可点搜索框旁的首页图标或再次点击顶栏“会话”返回搜索首页。工作区在窗口宽度不超过 980px 时收起左栏，点搜索框旁的“筛选”展开，Esc 可收起。统计页和设置页不显示侧栏，铺满整个内容区。会话列表、筛选项、排行和托盘使用工具名称和通用圆点标识来源。圆点配色与统计图一致，未知工具保留原名。

- 筛选栏（仅会话页）：只保留筛选条件——时间范围（从统计页点进来时）、agent、机器（多于一台时显示）、模型（支持多选，默认展示前 6 项，可展开全部并过滤）、项目目录和“包括子会话”开关，隐藏滚动条以免在 Windows 上出现多余滑块。项目目录默认只显示文件夹名（仅在重名时弱化附带最短区分父目录，悬停看完整路径），默认展示前 10 项，可展开全部并按关键词过滤，不设内嵌滚动区。筛选的值消失了（比如节点被移除）就自动去掉。
- 选中目录后，会话列表上方显示项目名和路径、主会话数、提问数、Token 总量、估算费用及各个 agent 的 Token 占比。摘要按目录、机器、Agent、模型和时间汇总，关键词只影响下方的搜索结果。子会话的用量计入总量，提问和会话数只计主会话。点击摘要将当前范围带到统计页，无时间限制时显示全部历史，不更改平时的统计时间偏好。未选择目录时只显示列表计数。
- 中栏：搜索框和会话列表（每页 60 条，向下滚动续载）。索引更新时静默换上新数据，已载入的条数和滚动位置不变，统计页同样不闪。输入法组词结束、停输 90 毫秒后搜索，回车立即搜索。结果最多显示前 100 个会话，带高亮片段，点片段直接跳到那条消息。列表和片段都能用键盘聚焦和打开。
- 右栏：会话阅读器。顶部是标题、agent、机器、时间、模型、token 与等效 API 费用（USD）、工作目录（本机的可以在文件管理器里打开）和恢复命令（节点上的会话用 `ssh -t`）。

阅读器首次取 24 条消息。点搜索片段时从命中前 8 条开始取，顶部显示已载入范围和总条数，可回到命中。向下滚动续载，点顶部的“载入更早的消息”往前读，补载每次最多 64 条。工具详情、折叠的思考/上下文/压缩摘要以及对话视图下收起的步骤组都在展开或搜索命中时才渲染。

阅读器的样式参照 Claude、ChatGPT 桌面端和 Antigravity 的会话：

- **对话**：用户的话是右侧的气泡，过长的先显示开头，可以展开；助手的回答不加框，按 Markdown 排版，正文最宽约 820px。两条用户消息间隔超过 30 分钟时，在中间写上时间。
- **对话大纲**：对话视图的左侧短线对应整场会话中用户发出的文字消息。悬停或聚焦可预览提问，点击或按回车跳到原文。上下键逐条预览，Home 和 End 跳到首尾。大纲只取消息序号和简短预览，跳到未加载的位置时按序号取附近的一页。
- **步骤**：每个工具调用和它的结果合成一行，写明做了什么（运行命令、读取、编辑、写入、搜索、网页、计划、子任务、消息、等待）和对象（命令、路径、关键词），右侧是耗时、增删行数或退出码，点开才看参数和输出。各 agent 的工具名和参数各不相同，`src/tools.ts` 把它们归到这几类：编辑显示成 diff（Claude 的 old/new、agy 的 Target/Replacement、Codex 和 omp 的补丁都一样），计划显示成清单，命令显示成 `$ 命令` 加输出，不认识的工具按字段列出。结果里 agent 自己加的记录头（Codex 的 `Wall time`、agy 的起止时间等）会去掉，换成耗时和退出码。Codex 的 code mode 把命令包在脚本里，只调一次 `exec_command` 或 `apply_patch` 的脚本按命令或编辑显示。
- **两种视图**：“步骤”逐行列出每个调用；“对话”把两段话之间的所有步骤和思考收成一行（“12 个步骤 · 运行命令 6 · 读取 4”），只看双方说了什么。选择记在本机。
- 思考默认折叠；注入的上下文默认隐藏，可以打开；上下文压缩显示成一条分隔线，可以展开看摘要。代码块带语言名和复制按钮。
- Markdown 用 DOMPurify 清理，不加载图片。搜索词在正文里用 CSS Custom Highlight API 标出，不改 DOM；跳到命中时会展开包着它的步骤。
- **会话内查找**。点击标题旁的放大镜或按 `Ctrl/Cmd+F`，按字面查找当前会话已索引的消息原文和工具名，忽略大小写。注入的上下文只在勾选显示时参与查找。后端按消息顺序返回命中序号，每条消息计一次。按 Enter 或 Shift+Enter 循环跳到下条或上条，按 Esc 关闭。查找和对话大纲共用按序号定位的逻辑，跨页只读取目标附近的消息。
- 会话里的链接只有 http/https 能点，交给系统浏览器打开，应用窗口本身从不跳转。

统计页：

- 顶部可选时间范围（1 天即近 24 小时、一周、30 天、全部、自定义），可多选 Agent、模型和机器（多于一台时显示）。项目筛选按目录名和完整路径搜索，一次选择一个项目，包含子目录。各图表、排行和点击后打开的会话列表沿用项目范围。
- 底部的「项目用量排行」按机器和完整工作目录分别统计，支持搜索项目名、路径或机器，按会话数、消息数、工具调用数、Tokens（含缓存读写）或估算费用排序，默认显示前 12 行，可展开全部。未记录目录的会话在各自机器下单列。点一行只查看这一台机器、这一目录下符合时间和模型条件的会话，若只有子会话则自动勾选「包括子会话」。会话页和摘要打开的统计页标明「仅此目录」，重新选择目录后恢复包含子目录的普通筛选。
- 六个概览数：会话数（附子会话数或日均）、你发出的消息数（附每会话平均轮数）、工具调用数（附每轮提问触发次数）、token 总数（附缓存命中率与输出量）、API 等效费用（USD，附 Prompt 缓存净省下的金额与单轮均值）、活跃时段或活跃天数（附最长连续天数）。
- 活动与 Token 趋势：3 天以内（含 1 天）按小时、92 天以内按天、两年以内按周、更长按月叠加柱子；可切换指标（Tokens / 费用 / 消息 / 工具调用）以及按 agent 或按模型分色（按模型时保留用量前列的模型，其余归入“其他”）；悬停显示各项拆分、token 构成与费用，点击柱子跳转到该时段的会话，下面可展开数据表。
- 全年活跃度热力图：过去一年每天你发出的消息数（受当前 Agent/模型/机器筛选），顶部列出当前连续天数、最长连续天数与最忙一天；颜色按有活动的日子的四分位分四档，点一天转到会话页。
- 深度统计两栏：
  - **时段规律**：按本机时区汇总每周 7×24 小时矩阵和顶部 24 小时边际分布，可切换消息/Tokens/费用/工具调用，列出高峰 3 小时时段、深夜（00–06）占比和周末占比。
  - **协作与工具画像**：归类各 agent 的工具动作分布（读取、运行命令、编辑、写入、搜索、子任务、计划、网页、MCP、脚本等，含 Codex code mode 解包与高频工具表）、四段式 Token 构成条（缓存读/缓存写/新输入/输出，附子会话占比与 Fast 模式费用），以及会话深度分布（1–2 / 3–10 / 11–30 / 31+ 轮的会话占比与 Token 占比对比）。
- 其他四张排行：重度会话（可按费用、Tokens 或轮数排序，点击直接打开会话阅读器）、模型（附缓存命中率）、agent（附每轮工具数与缓存命中率）、机器（多于一台时），均附带估算费用列，点一行转到会话页并带上相应的筛选（点中仅子会话使用过的模型或 agent 时自动开启“包括子会话”）。
- 按本机时区分天与分时段。子会话的消息是 agent 写的，不计入消息数和会话数，token 与工具调用计入。
- 图表按 `src/format.ts` 中的固定顺序排列 agent，每个来源都有固定配色，趋势图图例同时显示色块和工具名称。模型使用单独的 6 色色板。

设置页：

- 集中管理节点（添加/编辑远端 SSH 节点或 Windows 本机 WSL 发行版、检查、同步/全部同步、移除），查看本机索引库路径与各 agent 来源目录并手动重新扫描，管理 API 计价（离线内置基准表兜底、手动点击从 `genai-prices` + `models.dev` 更新缓存到 `prices.json`、快速发现未匹配单价的模型并添加自定义单价覆盖），以及控制“关闭窗口时留在托盘”开关。

系统托盘与菜单栏：

- 应用启动时在 macOS 顶部菜单栏和 Windows 通知区域常驻 `本` 图标（固定 `ID: "carben"` 以便系统记住排列和显示位置）：macOS 用 36×36 单色模板图自动适配明暗菜单栏与高亮，Windows 用 32×32 彩色图随任务栏深浅切换主笔画颜色并保留朱红副本横画。悬停提示实时显示今日轮数、活跃会话、token 总量或当前索引/同步进度。
- **左键点击**在图标旁弹出 368×492 的快捷面板（`mygo.NewFlyout` 加载 `/?tray=1`，macOS 用原生 `NSPopover` 带箭头与动画，Windows 用 Win11 圆角阴影浮窗并自动避开任务栏），失焦或按 `Esc` 收起：
  - Windows 在主窗口页面就绪后预加载隐藏的快捷面板。收起时清空搜索和筛选，保留面板 WebView；再次打开时先显示已有内容，再刷新摘要和最近会话。这样会多保留一个 WebView，避免每次点击都要等待 WebView2 启动。
  - 顶栏显示品牌、索引/节点同步状态（出错时可一键进设置）、刷新同步和打开主窗口按钮。
  - 顶栏下方紧贴置顶搜索框，面板打开即聚焦；空查询时显示「今日」摘要、各 agent 占比条、按 agent / 机器快速筛选的按钮与最近会话。摘要显示今日轮数、活跃会话和 token 总量，点击标题行可进入统计页。今日没有活动时，占比条标明「近 7 天」并显示该时段的数据。输入关键词时自动收起摘要以腾出列表空间，即刻跨机器全文检索并附命中片段；支持 `↑ ↓` 选择、`Enter` 一键复制恢复命令、`Cmd/Ctrl+Enter` 或点击行在主窗口中打开阅读，`Shift+Enter` 或点“在主窗口查看全部”可将当前搜索词与筛选直接带入主窗口。
- **右键点击**（macOS 含 Control-点击）弹出原生系统菜单：打开主窗口、快速搜索面板、今日汇总（点击进统计页）、最近 5 条会话子菜单、刷新索引、同步全部节点和退出。
- 应用持有单实例锁（再次启动唤醒已有主窗口）；开启“关闭窗口时留在托盘”时，关闭主窗口先隐藏到托盘（20 秒内重新打开瞬间恢复；持续隐藏超过 20 秒则销毁主窗口 WebView 并收缩后台内存，进程内保留当前视图状态，再次从托盘或 macOS Dock 唤出时重建窗口并无感恢复），目录监听和定时节点同步继续在后台运行。托盘前端入口与主窗口按需拆包加载，今日摘要和占比条通过专用近 7 天轻量接口读取。

快捷键包括 `Ctrl/Cmd+K` 聚焦全局搜索、`Ctrl/Cmd+F` 在会话内查找、`↑ ↓` 切换会话、`Esc` 关闭查找或清空全局搜索、`Ctrl/Cmd+Shift+C` 复制恢复命令。

## 10. 安全与隐私

- 对来源只读，只读第 6 节列出的文件；agy 的摘要库先复制再读，OpenCode 在原位置按会话表白名单只读查询。
- 不读凭据文件；omp 的 `credential_pin` 记录不解析、不入库。
- 从节点只复制会话文件和解析需要的元数据文件，规则见第 7 节；节点名、ssh 目标和 WSL 发行版/用户名只允许普通字符且不能以 `-` 开头，防止被当成 ssh 或 wsl.exe 参数。
- 数据目录权限 0700；Windows 上继承所在文件夹的 ACL。索引里有会话正文，所以便携包应放在只有自己能读的位置。
- 仓库里只放人工合成的测试数据；真实会话不进仓库，也不进日志。

## 11. 里程碑

1. **M1 本机**：十个 agent 的解析、索引、搜索、阅读，复制恢复命令或会话 ID；macOS 和 Windows 都能构建。
2. **M2 多节点**：节点设置、ssh 同步、按机器筛选。
3. **M3 阅读**：按工具类型显示步骤，对话和步骤两种视图。
4. **M4 统计**：活跃度热力图、按 agent、项目和机器的统计、token 用量趋势。
5. **M5 发布**：便携包 `bun run build`、`bun run build:windows`（`cmd/pack`）。GitHub Actions 在主分支和拉取请求上运行检查并构建 macOS arm64、Windows amd64 便携包。推送与 `mygo.json` 版本匹配的 `v` 标签后，工作流创建附带 ZIP 和 `SHA256SUMS` 的发布草稿，由维护者审核发布。

## 12. 决策记录

- **按机器和规范化的完整工作目录统计项目。** 同名文件夹、不同机器上的相同路径以及父子目录各自计数，避免合并无关会话或重复计算用量。

- **本机 OpenCode 只读查询会话表。** 同一数据库可能保存凭据，因此不复制整库、不查询凭据表。远程节点只传输用户选择导出的会话。
- **Cursor 编辑器会话只复制 ID。** 编辑器记录不能保证由 CLI 恢复，不生成可能指向其他会话的命令。

- **语言偏好交给 mygo 管理。** 让主窗口、托盘和原生菜单共用一种语言，切换时无需改写会话或重建索引。

- **WorkBuddy 只提供会话 ID。** 它与 CodeBuddy Code 的会话目录不同，不能假设系统里的 `codebuddy` 会打开桌面端的历史。

- **工具名称搭配通用圆点。** 名称直接标明会话来源，配色与图表对应，应用无需分发第三方品牌图形。

- **按消息序号定位搜索结果。** 利用已有的会话和序号索引，首次定位的传输量与命中深度无关，也不受单次请求条数上限影响。
- **相同的长上下文只存一份。** 项目规则和环境注入容易跨会话重复，独立存放便于复用；短消息仍直接存放，节省散列和索引开销。
- **存正文，不只存索引。** 数据库可以随时重建，不需要“回源核对”。远端会话离线也能读。代价是库会大一些，靠截断规则和压缩控制。
- **正文逐条压缩，不按会话分块压缩。** 分块能再小约三成（正文 110 MB 降到 85 MB 左右），但读一条消息、出一个搜索片段都要解整块，读写路径都更复杂；逐条压缩用标准库就够，读哪条解哪条。
- **本机活跃文件采用字节偏移增量追加，校验失败自动回退整文件重解析。** 活跃的 Codex/Claude 单文件可达数十到数百 MB，每 5 秒整文件重解与级联删插会造成严重 CPU 和 WAL 写放大；仅校验首尾 4 KB 哈希并从上次偏移追加解析完整行，同时保留 `omp` 首行原地改标题能力，既消除后台写放大又保证与全量解析结果一致。
- **关闭到托盘 20 秒后释放主窗口 WebView，视图状态保存在 Go 进程内存中。** 隐藏态常驻的 WebView 渲染与 GPU 进程占去主要后台内存；加 20 秒宽限期兼顾误关秒开，超时销毁后后台仅留轻量 Go 进程与原生托盘，再次打开自动还原上次页面、筛选和阅读会话。
- **中文两字词 + `unicode61` 分词，不用 `trigram`。** 原因见第 5 节。
- **节点的会话整份镜像到本地，不在打开时才去远端读。** 搜索之前总得读过一遍内容，按需读省不了传输，只省下存储；而镜像让节点关机或连不上时照样能搜能看，改了解析器重建索引也不用重新下载。镜像压缩后约是原文件的四分之一。
- **同步用 ssh + find + tar，不用 rsync。** Windows 默认没有 rsync，而且这样只有一套实现。
- **本机 WSL 通过 `wsl.exe` 镜像，不直接走 `\\wsl.localhost` 扫描。** 跨 9P 遍历大量文件和读 SQLite WAL 既慢又易踩锁问题，目录监听还会一直唤醒 WSL2 虚拟机；复用 `wsl.exe --exec sh -s` 镜像只需一套代码，WSL 关闭时照样离线搜索，并直接生成 `wsl -d` 恢复命令。
- **远端 sh 等 Carben 收完输出才退出。** Windows 自带的 OpenSSH（9.2 以前）在连接关闭时会丢掉还没交出去的输出，退出码照样是 0，每批最后一个文件因此总是残缺。让连接在 Carben 读到结尾之后才关，比在流尾补填充或要求用户换 ssh 可靠，也不多传一个字节。
- **用 mygo 的 Web 前端，不用它的原生 UI。** 会话阅读需要 Markdown 渲染和长文本排版，Web 前端更成熟。
- **数据库不做迁移，改版本号整库重建。** 库里没有来源以外的东西，重建只要几十秒，比维护迁移代码省事。
- **节点设置放在 `config.json`，不放数据库。** 数据库是可重建的缓存，设置不是。
- **远端脚本从标准输入交给 `sh -s`。** 远端登录 shell 不一定是 POSIX shell（fish 的引号和通配规则都不同），这样只要求它能启动 sh。
- **列文件用 `find | xargs stat`，不用 GNU 的 `find -printf`。** 这样 busybox 和 macOS 节点也能用，本机测试也能真正跑一遍远端脚本。代价是修改时间只有秒级精度。
- **工具结果按调用 id 配对，不按顺序。** Codex 的 `send_message`、`followup_task` 这类调用没有结果，按顺序配对会让后面的输出整体错位。
- **子会话默认隐藏。** 自动审查和子 agent 线程混在列表里会淹没用户自己开的会话。
- **活动按“会话 × UTC 小时 × 模型”存，不按天存。** 一天从几点开始取决于时区，按小时存就可以在读的时候用本机时区分天、画 1 天的小时趋势和 7×24 时段矩阵，换时区不用重建；加上模型维度后，同一会话中途切换模型的用量也能准确归到对应模型，统计查询仍只需几毫秒。
- **工具调用预聚合到 `tool_activity`，查询时不扫 `messages`。** `messages` 表行内保存了压缩正文 BLOB，按时间、agent、模型实时扫描它会读大量无关页；按“会话 × 小时 × 模型 × 工具”存一张轻量 `WITHOUT ROWID` 表，让带任意筛选条件的工具画像查询也保持在几毫秒内。
- **API 费用按 `(hour, model, tier)` 在读取时实时换算，不写死在索引库里。** 这样在设置页手动更新价格表或补充自定义模型单价后，全部历史统计和会话费用立即生效，不需要重建索引；内嵌 `builtin.json` 快照保证离线开箱可用。
- **Windows 无边框窗口用 `TitleBarHidden` + `HideWindowButtons` 自绘按钮，不用 `Frameless`。** 视觉上同样完全无原生标题栏并由顶栏自绘窗口控制按钮，同时保留 Windows 原生阴影、Win11 圆角和顶部缩放边缘。
- **统计不把子会话的消息算作“你发出的消息”。** 自动审查生成的消息会干扰用户活跃度统计，实际消耗的 token 仍计入用量。
- **页面就绪后才开始索引。** 首次索引会占满 CPU 和磁盘好几分钟，和首次冷启动的 WebView2 挤在一起时，Windows 上窗口白了半分钟；先让页面出来，用户至少看得到进度。
- **发布便携包，不做安装包。** 数据和应用在同一个文件夹，搬走、备份、删干净都是一步，也不用管理员权限。代价是包要放在能写的位置，macOS 下载的包可能因应用转移而需要另选可写目录，也用不上 mygo 基于安装的自动更新。
- **托盘面板在 `mygo.NewFlyout` 里复用 Web 前端（`/?tray=1`），托盘图标用纯 Go 按任务栏明暗实时栅格化。** 这样不引入 mygo 原生 UI 渲染器（控制体积并复用搜索高亮与样式主题），macOS 原生 `NSPopover` 与 Windows 11 浮窗行为由 mygo 统一处理，也不必为多 DPI 和深浅任务栏维护多份静态位图。
