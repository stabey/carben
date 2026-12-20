# Carben：开发约定

Carben 是一个桌面客户端，汇总多台机器上编码 agent（omp、agy、Codex、Claude Code、CodeBuddy Code、WorkBuddy、Pi、OpenCode、Cursor、Qwen Code）的会话，用来搜索、阅读和恢复会话。设计见 [docs/DESIGN.md](docs/DESIGN.md)。

## 技术栈

- Go 1.27.5+，纯 Go，不用 cgo；SQLite 用 `modernc.org/sqlite`。
- 桌面壳是 mygo `v1.0.0-beta.13`，CLI 用 `go tool mygo` 调用（版本固定在 go.mod）。配置写在 `mygo.json`。
- 前端：React 19 + TypeScript + Vite，包管理用 Bun。
- 平台：macOS 和 Windows 是一等平台，Linux 能跑即可。

## 目录

```
main.go                 桌面应用入口：窗口、绑定 services
e2e.go                  e2e 构建标签：链接 mygo automation 插件，用来驱动界面
internal/model          Session / Message 等类型
internal/agent          Agent 接口、运行环境；agenttest 是解析器测试共用的检查
internal/agents/<name>  各 agent 的解析器，testdata/ 下放合成样本
internal/agents         注册表
internal/jsonl          逐行读 JSONL，超长行只给开头
internal/store          SQLite：建表、写入、全文检索、统计
internal/textindex      中文两字词切分、查询改写、命中片段
internal/indexer        扫描来源、并行解析、增量索引
internal/nodesync       ssh + find + tar 把节点的会话复制到镜像目录
internal/nodes          应用和命令行共用的节点操作
internal/config         用户设置（config.json）：节点列表
internal/resume         恢复命令拼装和 shell 转义
internal/sessions       应用和命令行共用的会话操作
internal/paths          数据目录：便携包里的 data/
internal/app            绑定给前端的 Library、Nodes service，事件，目录监听
cmd/carben              命令行：index / search / show / resume / sources / nodes / node / probe / sync
cmd/pack                打便携包：应用 + bin/carben，打成 build/carben-<版本>-<os>-<arch>.zip
src/                    前端，界面文案见 src/i18n.ts；src/mygo.ts 是生成的，不要手改；src/tools.ts 归类各 agent 的工具调用
docs/DESIGN.md          唯一的设计文档
```

## 常用命令

```
go test ./...                          # 后端测试
go vet ./...
bun run typecheck                      # 前端类型检查
bun run test                           # 前端测试（工具调用的归类和解析）
bun run dev                            # 开发模式（go tool mygo dev）
bun run build                          # 本机平台的便携包（go run ./cmd/pack）
bun run build:windows                  # 从 Mac 打 Windows 便携包
GOOS=windows go build ./...            # 快速检查 Windows 能否编译
go run ./cmd/carben index && go run ./cmd/carben search "关键词"
go run ./cmd/carben probe <ssh 目标>          # 只看节点上有多少会话，不复制
GOFLAGS=-tags=e2e MYGO_AUTOMATION=<socket> go tool mygo dev   # 可用 mygo-automation 驱动界面
```

改了表结构或解析结果，把 `internal/store` 的 `schemaVersion` 加一，旧库会整库重建。

## 规则

1. **对 agent 的会话文件只读。** 不写、不改、不删，也不读凭据文件。
2. **仓库里只放合成数据。** 测试样本放在 `internal/agents/<name>/testdata/`，手写，不含真实内容。真实会话不进仓库、不进日志、不进 issue。
3. **跨平台。** 路径一律用 `filepath`；不要假设 `/` 或 `~`；涉及 shell 的地方分 POSIX 和 PowerShell 两种实现并测试；提交前跑一次 `GOOS=windows go build ./...`。
4. **文档只写现状。** 改了行为就在同一个提交里更新 `docs/DESIGN.md` 对应的段落。不写进度日志、验证记录、批次编号。重要决定在 DESIGN.md 第 12 节加一条，一两句话讲清楚为什么。
5. **测试跟着代码走。** 新解析器要有合成样本的测试；修 bug 先写能复现的测试。不为测试而测试，也不追求覆盖率数字。
6. **改动保持小而完整。** 一个提交做一件事，提交信息用英文，说清楚改了什么、为什么。
7. **依赖要克制。** 加新依赖前想想标准库能不能做；前端依赖同理。
