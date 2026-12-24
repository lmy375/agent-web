# agent-web

[English](README.md) | 简体中文

为安装在同一台机器上的编程智能体提供的远程浏览器界面。
目前支持 [Claude Code](https://docs.anthropic.com/en/docs/claude-code)、
[Codex](https://developers.openai.com/codex/cli)、
[OpenCode](https://opencode.ai)、
[Pi](https://github.com/earendil-works/pi)、
[DeepSeek Harness](https://www.npmjs.com/package/@deepseek-ai/dsh)、
[豆包](https://www.npmjs.com/package/@bytedance/doubao-cli) 和
[WorkBuddy](https://www.npmjs.com/package/@tencent-ai/codebuddy-code)——
不同的进程、不同的通信协议，统一到一个聊天界面。

单用户，没有账号体系。运行在本机 localhost 或私有网络 / VPN 后面。

```
┌──────────────────────┐  REST  /api/...                 ┌──────────────────────────────────┐
│ frontend             │ ──────────────────────────────► │ backend (Go)                     │
│ React / Vite         │  SSE   /api/threads/{id}/events │   Service ── kind-neutral policy │
│                      │ ◄────────────────────────────── │     │        + one thread list   │
│                      │  SSE   /api/events (directory)  │     ├── claudecode ── claude ────┼─► stream-json stdio
└──────────────────────┘                                 │     ├── codex ─────── codex ────┼─► JSON-RPC stdio
                                                         │     ├── opencode ──── opencode ─┼─► HTTP + SSE
                                                         │     ├── pi ────────── pi ───────┼─► JSON lines stdio
                                                         │     ├── dsh ───────── dsh ──────┼─► JSON-RPC stdio
                                                         │     └── acpclient ─── doubao /  ┼─► ACP stdio
                                                         │                       codebuddy│
                                                         └──────────────────────────────────┘
```

## 为什么统一成一种协议

每个 harness 对"对话"都有自己的理解：Claude Code 每个会话是一个子进程，用按行分隔的 JSON 通信；
Codex 是一个 `app-server` 通过 JSON-RPC 复用所有线程；OpenCode 是一个 HTTP 服务器，像调用普通 API 一样交互；
Pi 同样每个会话一个子进程，每条命令按发送时的 id 得到应答；DeepSeek Harness 每个会话一个子进程，
通过 stdio 传输按行分隔的 JSON-RPC 2.0。每个 harness 背后是相同的结构——
一轮对话、流式输出的文本与推理、带结果的工具调用，以及智能体停下来向你提问的时刻。

后端正是按这个结构建模，再把每个 harness 适配进来。结果是：切换智能体只会改变描述符提供的选项，
不会改变应用的工作方式——同样的对话记录、同样的权限卡片、同样的输入框。

## 功能

- 流式文本、推理和工具卡片，子智能体自己的工作嵌套在发起它的调用下面
- 权限请求、问题和计划审批，都在浏览器里作答
- 每个线程独立的模型以及智能体自身提供的可调项——创建线程时选择，之后随时修改，
  名称和取值方式与智能体本身保持一致
- 中断正在运行的一轮；在 harness 支持时，还可以在一轮进行中插入指令（steer）
- 输入框里的上下文圆环，显示上下文窗口、单轮费用和占用构成，数据来自 harness 的上报
- 整个工作区共用一个系统提示词，可以追加到各 harness 自身的指令后面，也可以替换它们
- 在消息中粘贴、拖入或选择图片
- 斜杠命令自动补全和 `@` 文件搜索，数据都由服务端提供
- 每个线程单独选择工作目录：直接输入路径，或点旁边的文件夹按钮浏览服务器所在的机器
- 右侧的文件、终端、浏览器和系统面板：懒加载文件树根目录跟随当前线程的工作目录（支持上传、下载、
  新建文件夹、删除和文本编辑），基于 PTY、通过 WebSocket 通信的终端（支持调整大小和重启），
  用于打开本地 HTML 文件、本机 localhost 服务和公网页面的 iframe 浏览器（网站拒绝被嵌入时会给出说明），
  以及实时展示服务器操作系统、CPU、内存、磁盘和显卡信息的系统看板
- 空闲的 harness 进程会被停止，并在下一条消息到来时透明地恢复
- 可选的单密码登录，同时保护 REST API 和事件流

## 前置条件

- Go 1.24（如果你的 `go` 版本较旧，`go.mod` 会自动拉取所需工具链）
- Node 22 和 [pnpm](https://pnpm.io/)
- 至少安装并登录一个智能体 CLI：

| 智能体 | 安装 | 登录 | 检查 | 适配时版本 |
| --- | --- | --- | --- | --- |
| Claude Code | `npm i -g @anthropic-ai/claude-code` | `claude login` | `claude auth status` | 2.1.270 |
| Codex | `npm i -g @openai/codex` | `codex login` | `codex doctor` | 0.153.2 |
| OpenCode | `npm i -g opencode-ai` | `opencode auth login` | `opencode models` | 1.18.31 |
| Pi | `npm i -g @earendil-works/pi-coding-agent` | `pi`，然后 `/login` | `pi --list-models` | 0.85.1 |
| DeepSeek Harness | `npm i -g @deepseek-ai/dsh` | 在 DSH 中登录 DeepSeek 账号，或设置 `DEEPSEEK_API_KEY` | `dsh --version` | 0.3.0-rc.3 |
| 豆包 | `npm i -g @bytedance/doubao-cli --foreground-scripts` | `doubao login` | `doubao auth status` | 2.41.1 |
| WorkBuddy | `npm i -g @tencent-ai/codebuddy-code` | `codebuddy` | `codebuddy --version` | 2.191.5 |

未安装或未登录的智能体仍会显示在界面中，呈置灰状态并注明原因——其他智能体照常可用。

DeepSeek Harness 需要 Node.js `^24.22.3 || >=26.13.1`；上方的 Node 22 只用于构建前端。

**适配时版本**指每个适配器编写并验证时所基于的版本。这些 CLI 都没有发布稳定的通信协议：
命令行参数、JSON-RPC 通知名称和事件字段会随版本变化，而适配器直接读取它们。因此版本更新的 CLI
通常仍能工作，只是会悄无声息地少掉某项具体功能（推理不再显示、工具卡片不再绘制），不会直接报错退出。
升级后如果发现某项功能消失，请先怀疑对应类型的适配器；`AGENT_WEB_E2E=1 go test ./internal/server/ -v`
会驱动 Claude Code 调用真实的 CLI 进行测试。

## 快速开始

开发模式，前后端都支持热重载：

```bash
./dev.sh
```

打开 http://localhost:5173。脚本首次运行时会安装前端依赖，在前端源码比上次构建更新时把前端构建到
`backend/internal/webui/dist`，使用 Vite 自带的模块替换运行前端，并在任何 Go 文件变化时重新编译、
重启后端——编译失败时正在运行的服务器会保持运行，并打印编译器输出。
Vite 把 `/api` 代理到 `AGENT_WEB_PORT`（默认 8000）上的后端；端口被占用时脚本会停止并指出占用它的进程。
Ctrl-C 同时停止前后端。

单进程模式：

```bash
cd frontend && pnpm install && pnpm build
```

```bash
cd backend && go run ./cmd/agentweb
```

后端随后在 `AGENT_WEB_HOST:AGENT_WEB_PORT`（默认 `127.0.0.1:8000`）上同时提供 API 和
`backend/internal/webui/dist`。

直接从 GitHub 运行，无需 clone，也无需 Node——构建好的前端已经内嵌在二进制里
（`backend/internal/webui/dist`）：

```bash
go run github.com/lmy375/agent-web/backend/cmd/agentweb@latest
```

在 `frontend/` 下执行 `pnpm build` 会直接写入 `backend/internal/webui/dist`，没有单独的复制步骤：
修改前端后把重新构建的目录和源码一起提交即可。已提交的副本过期时 CI 会拒绝这次推送；
被跟踪的副本始终是一份可以运行的构建，所以即使忘了重新构建，默认分支仍然可以直接启动。

## 创建线程

新建线程对话框会问三件事：使用哪个智能体、如何运行、在哪个目录。选项一排自所选智能体的描述符——
它的模型列表和自身提供的可调项——因此没有推理强度选项的智能体会少显示一个控件，
切换智能体时这一排会重新绘制，不会把对该智能体无意义的取值带过去。可调项沿用 harness 的叫法：
Claude Code 提供 `permission-mode` 和 `effort`，Codex 分别提供 `approvalPolicy` 和 `sandbox`
（因为 app-server 就是这么询问的），OpenCode 提供其配置中定义的 `agent` 列表，
Pi 提供 `thinking`（即 `pi --thinking` 接受的等级），DeepSeek Harness 提供 `reasoning_effort`
（即其配置上报的等级），豆包提供 `permission-mode` 和 `effort`，WorkBuddy 提供 `permission-mode` 和 `thought_level`。
每个选项默认采用该智能体上报的值，之后可以在输入框中修改。

工作目录是线程创建后唯一不能更改的选择，所以对话框会把这一点写清楚：输入路径，
或点文件夹按钮浏览服务器所在的机器。停在哪个目录，线程就使用哪个目录。

## 对话展示

连续的工具调用和推理会归并成一条折叠的活动摘要，即使它们来自不同的智能体消息。
展开摘要可以浏览每次调用，再展开某次调用可以查看它的输入、输出、图片和子任务。
回复、用户消息、错误和审批请求保持可见。活动摘要会显示运行中、失败和缺少结果等状态，
并附带其中最新的一行推理——在一轮运行期间它表现为实时状态行，也是折叠分组唯一会显示的推理内容。
推理预览使用原文摘录。所有控件都支持中英文，并且可以用键盘展开。

## 系统提示词

设置页面里保存着整个工作区共用的一个系统提示词，以及一个模式选项，说明它对 harness 自身指令的处理方式：
**追加**会加在原有指令后面，**尽可能替换**会在 harness 支持的地方替换原有指令、不支持的地方改为追加。
每个智能体具体如何处理，来自它的描述符，并在同一个对话框里显示在旁边。

| 智能体 | 追加 | 替换 | 实现方式 |
| --- | --- | --- | --- |
| Claude Code | 支持 | 支持 | `--append-system-prompt` / `--system-prompt` |
| Codex | 支持 | 支持 | `thread/start` 上的 `developerInstructions` / `baseInstructions` |
| OpenCode | 支持 | 不支持 | 消息的 `system` 字段，与服务端自身的基线指令一起携带 |
| Pi | 支持 | 支持 | `--append-system-prompt` / `--system-prompt` |
| DeepSeek Harness | 支持 | 不支持 | 生成的 `--patch` 覆盖层设置系统提示条目的 `personaSuffix`，并保留其默认的 `personaPrefix` |
| 豆包 | 不支持 | 不支持 | 它的 ACP 服务端不提供系统提示词能力 |
| WorkBuddy | 不支持 | 不支持 | 它的 ACP 服务端不提供系统提示词能力 |

线程在创建时取得当时的提示词，并一直沿用：**修改设置只影响之后创建的线程，不会影响正在进行的对话。**
各 harness 在进程启动或对话打开时读取提示词，因此如果跟随之后的修改，
就会出现之前的轮次用一套指令、之后的轮次用另一套指令的情况。

替换会替换整个提示词：harness 自身的指令包含如何使用工具的说明，取消这些说明会改变智能体的工作方式，
影响的不仅是行文风格。

## 界面语言

前端支持简体中文和英文。语言选择器位于设置页面，从侧边栏底部打开（在登录页和连接错误页上没有侧边栏，
选择器会单独显示）。选择会保存到服务端，因此换浏览器也会跟随你；`localStorage` 中的副本供首次渲染
和两个没有会话的页面读取，因为它们无法询问服务端。尚未选择过语言的安装会跟随浏览器支持的语言偏好，
默认回退到英文。切换语言会保留当前对话和未发送的草稿。

界面翻译位于 `frontend/src/i18n/en.ts` 和 `zh.ts`，两者共用带类型定义的键。
对话内容、路径、模型名称和服务端原始诊断信息保持原文语言。

## 配置

以 `AGENT_WEB_` 为前缀的环境变量，从环境或后端工作目录下的 `.env` 文件读取。
参见 [backend/.env.example](backend/.env.example)。

| 变量 | 默认值 | 用途 |
| --- | --- | --- |
| `AGENT_WEB_ROOT_DIR` | `~/agent-web-workspace` | 新线程的默认工作目录；目录选择器可以另选 |
| `AGENT_WEB_DATA_DIR` | `~/.agent-web` | 线程注册表、登录密钥，以及生成的 Pi、DSH 和 WorkBuddy 模型配置目录 |
| `AGENT_WEB_AGENTS` | 全部 | 要暴露的类型，按顺序用逗号分隔：`claude_code,codex,opencode,pi,dsh,doubao,workbuddy` |
| `AGENT_WEB_CLAUDE_PATH` / `CODEX_PATH` / `OPENCODE_PATH` / `PI_PATH` / `DSH_PATH` / `DOUBAO_PATH` / `WORKBUDDY_PATH` | 从 `PATH` 查找 | 显式指定 harness 可执行文件 |
| `AGENT_WEB_CLAUDE_OAUTH_TOKEN` | 未设置 | 来自 `claude setup-token` 的令牌，在没有 `claude login` 时使用 |
| `AGENT_WEB_IDLE_TIMEOUT_S` | `900` | 空闲 harness 进程在多少秒后被停止 |
| `AGENT_WEB_HOST` / `AGENT_WEB_PORT` | `127.0.0.1` / `8000` | 监听地址 |
| `AGENT_WEB_STATIC_DIR` | 仓库中存在 `backend/internal/webui/dist` 时用它，否则用内嵌副本 | 要提供的前端构建产物 |
| `AGENT_WEB_PASSWORD` | 未设置 | 网页界面密码；未设置则不启用登录页 |
| `AGENT_WEB_AUTH_TTL_S` | `2592000`（30 天） | 一次登录的有效时长 |
| `AGENT_WEB_COOKIE_SECURE` | 自动 | 强制给登录 Cookie 加上 `Secure`；自动表示在 https 下开启 |
| `AGENT_WEB_ALLOWED_ORIGINS` | 未设置 | 允许调用 API 的精确来源；未设置时等同于同主机，监听回环地址时还允许回环来源 |
| `AGENT_WEB_ALLOW_NO_AUTH` | `false` | 允许在没有密码的情况下绑定非回环地址 |

### 登录

设置 `AGENT_WEB_PASSWORD` 后重启。登录成功后，服务器会写入一个带 HMAC 签名的令牌到
httpOnly、SameSite=Lax 的 Cookie 中，它同时用于 REST 调用和 SSE 事件流——`EventSource`
不能附加请求头，所以 Cookie 是唯一能同时覆盖两者的凭据。登录失败会按 IP 和全局两个维度限流。

签名密钥由密码和 `AGENT_WEB_DATA_DIR/auth_secret` 中每个安装随机生成的密钥共同派生，
因此**修改密码会让所有浏览器退出登录**，重启则不会。

不设置密码会关闭登录校验，这只允许在回环地址上使用：在其他地址上不设密码时服务器会拒绝启动，
因为每个线程都拥有你本机的 shell 和文件系统访问权限。只有在端口另有保护（VPN、SSH 隧道、
带认证的反向代理）时才应使用 `AGENT_WEB_ALLOW_NO_AUTH=true` 绕过这一限制。

## API

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/auth/status` | 公开。是否需要密码以及当前浏览器是否已登录 |
| POST | `/api/auth/login` / `logout` | 公开。设置或清除登录 Cookie |
| GET | `/api/config` | 默认工作目录和主目录 |
| GET / PUT | `/api/settings` | 界面语言和工作区系统提示词 |
| GET | `/api/agents` | 每个智能体一份描述符：能力、模型、命令、默认值、安装命令、不可用的原因 |
| GET | `/api/system` | 实时主机概览：操作系统、CPU、内存、磁盘和显卡 |
| GET | `/api/fs/dirs` | `?path=` 下的子目录，供工作目录选择器使用 |
| GET | `/api/files/tree` | `?path=` 对应的文件浏览器某一级目录 |
| GET / PUT | `/api/files/content` | 读取或保存编辑大小上限内的 UTF-8 文本文件 |
| POST | `/api/files/folder` | 新建一个文件夹 |
| DELETE | `/api/files?path=` | 删除文件或整个文件夹 |
| POST | `/api/files/upload` | 多部分上传（`dir` 字段加一个 `file` 部分） |
| GET | `/api/files/download?path=` | 以附件形式下载文件 |
| GET | `/api/files/preview/{path...}` | 供浏览器面板使用的本地文件，通过 CSP 沙箱隔离，脚本无法访问应用自身来源 |
| GET | `/api/browser/probe?url=&origin=` | 检查 URL 是否允许 iframe 嵌入：`X-Frame-Options`、CSP `frame-ancestors`、混合内容 |
| WS | `/ws/terminal?cwd=&cols=&rows=` | PTY 终端：传入 JSON 格式的 `input`/`resize` 帧，返回二进制输出和 `exit` JSON 帧 |
| GET | `/api/events` | SSE。所有线程的 `thread_updated` 和 `thread_deleted` |
| GET / POST | `/api/threads` | 线程列表（keyset 分页 `cursor`）/ 创建线程 |
| GET / PATCH / DELETE | `/api/threads/{id}` | 详情（待处理交互、上下文用量、上一轮）/ 重命名 / 删除 |
| GET | `/api/threads/{id}/messages` | 已定稿的对话记录，用 `before` 向前翻页 |
| GET | `/api/threads/{id}/events` | SSE。只推送增量 |
| POST | `/api/threads/{id}/input` | `prompt`、`interrupt`、`steer`、`set_options`、`interaction_response`。总是返回 204 |
| GET | `/api/threads/{id}/files/search` | `@` 面板，限定在线程的目录内 |

线程 id 的格式是 `<agent_kind>:<id>`，所以服务端按前缀路由，从不需要查询归属。
命令只返回 204，不返回其他内容：命令产生的所有结果都通过事件流送达。

**请按这个顺序连接：先打开 `/events`，再 GET 详情，最后 GET 消息。** 在请求返回之前到达的事件
只可能是重复事件，客户端按 id 丢弃。反过来则会丢失落在间隙里的事件——而权限请求恰恰可能出现在那里。

## agent-one SDK、命令行工具与 ACP 桥接

所有 harness 适配器、线程服务、协议类型和 Hub 都放在独立的 Go 模块
[agent-one](agent-one) 中。网页后端只导入 `github.com/lmy375/agent-web/agent-one`；
新增一种 agent 只需在 `agent-one/agents/` 下添加后端，并在 `agentone.New` 中增加一个分支，
HTTP 层无需改动。

该模块同时构建 `agent-one` 命令行工具：

```bash
cd agent-one && go build -o agent-one ./cmd/agent-one
```

| 命令 | 用途 |
| --- | --- |
| `agent-one agents [--json]` | 列出内置 agent 以及每种能否启动会话 |
| `agent-one sessions [--json] [--limit N]` | 列出共享线程注册表中的所有会话 |
| `agent-one show <thread-id> [--json]` | 查看单个会话的详情和对话记录 |
| `agent-one new --agent KIND [--cwd DIR] [--model MODEL] [--set k=v]... [--prompt TEXT] [--json]` | 以任意 agent 创建会话；带 `--prompt` 时持续输出事件直到本轮结束（`--json` 每行输出一个 SDK 事件） |
| `agent-one acp [--agent KIND]` | 通过 stdio 提供 ACP 桥接 |

命令行工具读取同样的 `AGENT_WEB_*` 环境变量，默认值保持一致，
因此它看到的会话和 harness 路径与网页服务器相同。

`agent-one acp` 实现 Agent Client Protocol（JSON-RPC 2.0，stdio 上每行一条 JSON 消息）：
`initialize`、`session/new`、`session/load`、`session/resume`、`session/list`、`session/prompt`、
`session/cancel` 和 `session/set_config_option`，并发送 `session/update` 通知和
`session/request_permission` 权限请求。`--agent` 指定默认类型；客户端可以在 `session/new` 的
`_meta: {"agent-one": {"agent": "codex"}}` 中为单个会话选择类型。模型选项和 agent 设置通过
`configOptions` 暴露。`session/new` 中的 `mcpServers` 必须为空，因为 MCP 服务器由各 harness 自行配置。

SDK 事件流直接采用 ACP `session/update` 的类型名和字段结构：`agent_message_chunk`、
`agent_thought_chunk`、`user_message_chunk`、`tool_call` 和 `tool_call_update`。消息编号、
块位置、详细工具分类以及增量参数与输出增量放在 `_meta["agent-one"]` 中，ACP 允许每个更新对象
携带 `_meta`。ACP 没有对应变体的事件（`turn_started`、`turn_usage`、`turn_finished`、
`context_usage`、`context_boundary`、`background_tasks`、`background_task_finished`、
`notice`、`error`、`interaction_request`、`interaction_resolved`、`thread_updated` 以及落定的
`user_message`、`assistant_message` 快照）通过 `_agent-one/event` 通知发送，参数为
`{sessionId, event}`。`initialize` 在 `agentCapabilities._meta["agent-one"]` 中声明这组扩展；
不认识以下划线开头方法的 ACP 客户端会忽略该通知。网页服务器和命令行工具通过 SSE 与 JSON 行
消费同一套 SDK 事件，ACP 桥接只调整外层封装，无需转换更新字段。

## 工作原理

- [agent-one/protocol](agent-one/protocol)——共享词汇表。
  有闭合枚举，每个成员都有注释说明它对应的原生值；20 种服务端事件；5 种客户端命令；3 种交互类型。
- [agent-one/chat](agent-one/chat)——`Service` 按类型分发，是所有类型无关策略的唯一所在。
  `Registry` 是 SQLite 数据库，保存这个界面创建的线程、首次打开时从各 harness 本地历史生成的线程记录，
  以及一行工作区设置；`ThreadRecord` 既是数据行也是映射后的模型，数据库结构每次启动都会迁移。
  `Service` 把注册表记录和各 harness 自己列出的本地会话按原生 id 去重合并，因此在终端启动的会话也会出现在目录里并能在浏览器打开；
  首次打开、重命名、修改选项或发送消息时写入注册表记录。
  `Hub` 把事件分发给按线程和按目录订阅的客户端。
- [agent-one/agents/claudecode](agent-one/agents/claudecode)——
  `claude --print --input-format stream-json`，控制通道复用在同一组管道上（`initialize`、`interrupt`、
  `set_model`、`get_context_usage` 以及 CLI 的 `can_use_tool` 请求）。每个活跃线程一个子进程，
  空闲时回收，恢复时使用 `--resume`。`--thinking-display summarized` 让推理内容携带文本一起到达。
  目录从 `~/.claude/projects` 下的转录文件读取本地会话。
- [agent-one/agents/codex](agent-one/agents/codex)——所有线程共用一个
  `codex app-server`，通过 stdio 传输 JSON-RPC，通知按 `threadId` 路由，审批以 JSON-RPC 响应作答。
  启动时传入 `-c model_reasoning_summary=detailed`，否则服务端完全不会输出推理内容。
  目录通过 `thread/list` 列出所有 provider 的会话。
- [agent-one/agents/opencode](agent-one/agents/opencode)——自己托管一个
  `opencode serve`，所有线程共用一个 SSE 订阅，每个调用通过 `?directory=` 限定到线程所在的项目。
  目录读取 `/session` 列出所有项目的会话。
- [agent-one/agents/pi](agent-one/agents/pi)——`pi --mode rpc`，
  每个活跃线程一个子进程，两个方向每行一个 JSON 对象，每条命令按 id 应答。新线程把 pi 的会话 id
  固定为自己的 id；被回收的线程通过 `--session` 重新打开 pi 指定的会话文件，历史记录直接从该文件读取。
  目录同时扫描 pi 自己的 agent 目录和生成的 `<AGENT_WEB_DATA_DIR>/pi-agent` 目录下的会话。
- [agent-one/agents/acpclient](agent-one/agents/acpclient)——豆包（`doubao acp serve`）和 WorkBuddy（`codebuddy --acp`）共用的
  ACP over stdio 适配器，每个活跃线程一个子进程，空闲时回收并用 `session/load` 恢复。
  新线程来自 `session/new`，审批和退出计划来自 `session/request_permission`，WorkBuddy 的历史记录从本地 JSONL 转录文件读取。
  目录通过 ACP `session/list` 列出会话，WorkBuddy 还会合并扫描本地 JSONL 项目目录。
  配置了工作区模型端点时，WorkBuddy 通过生成的 `<AGENT_WEB_DATA_DIR>/workbuddy/models.json` 使用该端点，
  其配置目录中的 `projects` 链接回原目录以共享转录，无需登录账号；豆包始终使用账号登录后的模型列表。
- [agent-one/agents/dsh](agent-one/agents/dsh)——`dsh --profile sdk`，
  每个活跃线程一个子进程，通过 stdio 传输按行分隔的 JSON-RPC 2.0，审批和问题以 JSON-RPC 响应作答。
  由于 SDK profile 没有列出模型的调用，探针启动一次性的 `--profile acp` 会话读取模型列表和推理等级。
  被回收的线程通过 `session/resume` 恢复；历史记录直接从 `$DSH_HOME/sessions` 下 zstd 压缩的 JSONL 日志读取，
  目录也从这里发现本地会话。
- [frontend/src/store/transcript.ts](frontend/src/store/transcript.ts)——用同一个函数折叠实时事件和回放历史，
  因此刷新页面后的渲染结果与实时事件流完全一致。

有三个设计决定值得一提：

1. **目录级事件流。** `thread_updated` 本可以只放在线程自己的事件流里，但那样浏览器侧边栏只能轮询，
   所以 `/api/events` 一次推送所有线程的目录事件。
2. **共享一个注册表并合并各 harness 的本地历史。** 各 harness 继续列出自己的会话，目录把本地列表和共享注册表合并；
   在其他地方创建的会话首次打开时才写入一行记录，后续所有命令都操作同一条记录，无需为每个后端单独建库。
3. **单密码校验代替逐用户身份**，`cwd` 只校验"是绝对路径、存在、是目录"，不限制在固定的项目根目录集合内。

## 注意事项与限制

- 各智能体的能力并不相同，界面会如实标出：Codex 没有计划模式，Claude Code 不能在一轮进行中插入指令，
  所以不会为它们绘制相应控件。OpenCode 没有推理强度选项，并且只上报 token 数量而不上报窗口大小，
  所以显示数字而不是圆环。可调项的名称也不翻译——某个控件写着 `bypassPermissions`，
  是因为 CLI 就是这么命名的，界面和 `claude --help` 用同一个词，比一个好看却和任何 harness 都对不上的词更有用。
  DeepSeek Harness 不能在一轮进行中插入指令，也不上报费用，所以不会绘制这两个控件；它的消息也不携带图片。
- DeepSeek Harness 的 SDK profile 没有取消调用：中断一轮会关闭子进程，下一条消息启动新进程并恢复该会话。
  它的模型选择器同时列出 `deepseek-official/*` 模型（需要 `DEEPSEEK_API_KEY` 或 DSH 中保存的模型密钥）
  和 `deepseek-account/*` 模型；配置上报的默认模型是 `deepseek-official/deepseek-v4-flash`，
  只登录了账号时请选择账号模型。
- Pi 自身没有工具审批：`read`、`bash`、`edit` 和 `write` 在模型调用时立刻以后端的权限执行，
  在浏览器里和在终端里一样，所以 Pi 线程不会出现权限卡片。Pi 所有者安装的扩展弹出的对话框
  （`select`、`confirm`、`input`、`editor`）会作为问题发送到浏览器。
- 每个线程同一时间只运行一轮。一轮运行期间发送的消息会被 `thread_busy` 拒绝；
  请先点停止，或在智能体支持时使用插入指令（steer）。
- 每条消息携带一个随机 ID。重复发送同一个 ID 是空操作，同一个 ID 搭配不同内容则是冲突——
  所以连接断开后重试不会造成一轮重复执行。记录保存在内存中：重启后丢失，最多导致一轮重复执行，不会造成消息丢失。
- 线程的工作目录在创建时固定。Claude Code 把对话记录保存在该路径哈希命名的目录下，Pi 保存在以该目录命名的文件夹下，
  所以移动线程会让它的历史记录失去关联。
- 工作区提示词在每个线程创建时读取一次。如果线程对应的 harness 无法替换自身指令，
  它会以追加方式携带提示词，设置页面的智能体列表在保存前就会说明这一点。
- 实时状态只代表当前进程。待处理的交互、上下文用量和上一轮费用来自运行中的 harness，
  所以服务器重启后它们会变空，对话记录则不会。
- 登录后获得的权限与运行后端的用户完全一致，包括 `/api/fs/dirs`，它可以列出该用户能读取的任何目录。
- 如果端口在本机之外可达，请通过 https（或隧道）提供服务：明文 http 下密码和 Cookie 会明文传输。
