# Hajimi Go

**想直接使用 QQ 机器人？** 私聊发送 `菜单` 查看自己可用的功能，或阅读 [哈基米 使用指南](哈基米%20使用指南.md)。群里请从成员列表 @ 机器人再发 `菜单`。

从 [上游项目](https://github.com/majmadoka/madoka) 的 Rust 版本 `0e4a289` 开始迁移，QQ 和平台工具继续对照 `fe15421`，保留原项目的 [MIT 许可证](LICENSE)。

[平台和附件](media-notes.md) · [会话和后台](jobs-notes.md) · [模型和运行时](runtime-notes.md)

## 哈基米 日常使用和部署

[QQ 使用指南](哈基米%20使用指南.md) · [Linux 服务脚本](scripts/server/) · [记忆配置](memory-notes.md)

仓库提供源码和配置模板。真实账号、密钥、会话、个人设定和服务器连接脚本请自行保存在本地。首次启动前配置允许访问的用户和群。

| 能力 | 入口与限制 |
|---|---|
| 群聊防循环 | [loop.go](core/loop.go) 按群和发言人判断，快速互引先取消引用，再进入冷却。主动插话和管理员不计入 |
| 重启续聊 | [sessions.go](core/sessions.go) 原子保存近期问答、会话索引和名单 |
| 引用和合并转发 | [forward.go](core/forward.go) 按事件编号查找，限定引用所属聊天，转发最多 5 层、80 个节点、8000 字 |
| 记忆召回 | [recall.go](core/recall.go) 按中文双字、英文单词和记忆名称检索，不依赖外部索引 |
| 分群设置 | [group_profile.go](core/group_profile.go) 管理员私聊调整模型、人设、插话频率、上下文及长消息折叠 |
| 联网 | [web.go](core/web.go) 显式命令触发。搜索和调研使用 [DeepSeek 搜索接口](https://api-docs.deepseek.com/zh-cn/guides/search/)，网页阅读只接受公网 HTTP、HTTPS 标准端口 |
| QQ 互动 | [native.go](core/native.go) 表情、发起人戳一戳和贴纸。贴纸放在状态文件旁的 `stickers/`，单张最多 2 MiB。长群回复由 [Kovi 通道](channels/src/qq.rs) 合并 |
| 多步资料任务 | [agent.go](core/agent.go) 只在管理员私聊显式触发，复用工具轮次上限，允许只读检索和算术 |

## 第一步 · 消息解析

[core.ParseIncoming](core/commands.go) 负责解析消息。输入是渠道处理过的消息文本和群聊、提及、引用标记，返回 `(Command, bool)`。第二个返回值表示是否直接触发机器人。

在本目录运行[示例](core/commands_test.go)。

```sh
go test ./core -run ExampleParseIncoming -v
```

群里提及机器人并发送 `/a fork 到哪了` 会得到 `ForkSide` 和参数 `到哪了`。去掉提及标记后，第二个返回值为 `false`。解析器只识别命令。会话管理器在此基础上处理以下操作。

## 第二步 · 会话管理

[SessionManager](core/sessions.go) 接收与解析器相同的 `Incoming`。调用方传入渠道和用户 ID，群聊还要设置 `IsGroup` 和 `GroupID`。群内的提及与引用规则沿用第一步。

| 输入 | 返回结果 |
| --- | --- |
| 普通提问 | 归入当前会话，没有会话时自动创建 |
| `/a new` | 解除当前绑定，下一条有内容的消息再创建会话 |
| `/a new 分析日志` | 新建会话并计入第一条消息 |
| `/a ls` | 列出最近 12 个会话，星号标记当前会话，只有管理员能查型号和短 UUID |
| `/a 1` | 切换到本聊天的 1 号会话。编号不存在或属于其他聊天时返回 `ErrSessionNotFound` |

在项目目录运行[会话示例](core/sessions_test.go)，即可看到新建、切换、隔离、共享和恢复过程。示例使用临时文件。

```sh
go test ./core -run TestSessionManager -v
```

- 应用启动时用第三步的 `cfg.OpenSessionManager()` 打开一次，所有渠道共用同一个实例，调用 `manager.Handle(msg)`。底层的 `core.OpenSessionManager(path)` 不读取配置，也不执行名单检查。同一文件不支持多个实例或进程同时写入。
- 私聊按用户 ID 和完整权限标记隔离，群聊按群 ID 共享，切换会话对全群生效。
- `Current.ID` 为 0 表示本次未返回会话。未触发时 `Command` 为零值，其他暂未实现的命令只返回解析结果。
- Go 版独立 JSON 文件保存编号、会话顺序、消息数和首条提问的明文预览（最多 28 个字符，超长追加省略号）。请使用独立路径，例如 `data/sessions.json`。此接口仅管理会话，模型调用见第四步。

## 第三步 · 配置管理

使用 [Go 版模板](hajimi.example.toml) 和 [core.LoadConfig](core/config.go)。在项目根目录执行 `cp -n hajimi.example.toml hajimi.toml`，再按需编辑。配置解析使用 `github.com/BurntSushi/toml`。以下示例可放在调用方的 Go 程序中。

```go
package main

import (
    "fmt"
    "log"

    "hajimi-go/core"
)

func main() {
    cfg, err := core.LoadConfig("")
    if err != nil {
        log.Fatal(err)
    }
    sessions, err := cfg.OpenSessionManager()
    if err != nil {
        log.Fatal(err)
    }
    result, err := sessions.Handle(core.Incoming{
        Channel: "qq", UserID: 7, Text: "分析日志",
    })
    if err != nil {
        log.Fatal(err)
    }
    fmt.Println(result.Current.ID, result.Current.Preview)
}
```

- 文件查找顺序为 `LoadConfig(path)` 显式路径、`HAJIMI_CONFIG`、当前目录的 `hajimi.toml`。仅最后一种允许缺失并使用默认值。指定文件缺失、格式错误、未知字段和无效渠道会报错。请使用 Go 版模板，Rust 版包含尚未迁移的字段。
- `HAJIMI_CHANNEL_BACKEND` 与 `HAJIMI_STATE_PATH` 非空时覆盖 TOML 的同名设置。默认渠道是 `qq_onebot`，默认会话文件是 `data/sessions.json`。会话文件相对路径以配置文件所在目录为准，支持 `~/`。修改配置后重新启动调用方生效。
- 当前只启用 QQ。渠道配置使用 `qq_onebot`。传入消息的 `Channel` 可以为 `qq` 或 `qq_onebot`。
- QQ 的私聊和群聊白名单分别是 `allowed_users`、`allowed_groups`，空名单允许全部。
- QQ 先检查主人和完整权限名单，再检查忽略名单，最后检查白名单。只有启用的渠道可以写入。权限由配置计算，调用方须提供可信的用户和群 ID。被拒绝的消息返回零值，不创建会话。
- 本阶段只在本地处理传入的消息，不启动 QQ 连接。运行 `go test ./core -run 'TestLoadConfig|TestConfiguredSessions' -v` 可查看配置和会话联动验证。

## 第四步 · 调用大模型

[本地终端](cmd/chat/main.go) 使用 [Chat.Handle](core/chat.go) 和 [HTTP 客户端](core/model.go)，复用渠道权限、命令解析和会话管理。支持普通与 SSE 模型响应，终端展示合并后的文本。不会连接 QQ。

在 `hajimi-go` 目录下选择一个后端，并在终端环境中提供对应的密钥。请勿把真实密钥写进示例或提交到仓库。

| 后端 | `model_backend` | 密钥 | 模型名 | 自定义接口地址 |
| --- | --- | --- | --- | --- |
| OpenAI 兼容 Chat Completions | `openai_api`（默认） | `OPENAI_API_KEY` | `OPENAI_MODEL` | `OPENAI_API_BASE` |
| [DeepSeek](https://api-docs.deepseek.com/zh-cn/) | `deepseek_api` | `DEEPSEEK_API_KEY` | `DEEPSEEK_MODEL`（默认 `deepseek-flash`） | `DEEPSEEK_API_BASE` |
| Claude Messages | `claude_api` | `ANTHROPIC_API_KEY` | `CLAUDE_MODEL`（需指定） | `ANTHROPIC_API_BASE` |

使用 DeepSeek 时将 `model_backend` 设为 `"deepseek_api"`，其余参数见模板的 `[deepseek]`。管理员可在 QQ 中发 `/a model` 查看当前模型及服务清单，用 `/a model switch 型号` 在 `selectable_models` 内选择。群里切换对本群生效，私聊切换对当前私聊生效，重启后保留。用 `/a model switch default` 恢复角色默认型号。不同模型按各自费率计费。

可用 `HAJIMI_MODEL_BACKEND` 覆盖后端。上表的非空环境变量优先于 [模板](hajimi.example.toml) 中对应的 `api_key`、`model`、`api_base`。请确认目标地址可信。程序会将当前问题、同会话的近期问答，以及本轮适用的人设和记忆发给该服务，可能产生费用。

```sh
# 使用默认后端，提前设置 OPENAI_API_KEY
go run ./cmd/chat -channel qq -user 7
```

这里的渠道和用户号用于本地模拟私聊，需满足配置中的访问规则。建议首次试用时用 `HAJIMI_STATE_PATH=data/demo.json` 隔离会话索引。输入问题后按回车，等待回复期间按 Ctrl+C 可取消本次请求。

- 普通提问和 `/a new 问题` 会请求模型，任务调度命令的行为见第六步。输入 `/a new`、`/a ls`、`/a 1` 只操作本地会话。`/exit` 退出。
- `max_history_messages` 默认每个会话保留 40 条消息，按完整问答对截取。成功的提问和最终回答以明文保存在会话文件里，重启后可继续聊天。附件二进制、系统提示、工具中间结果不写入该记录。回答可能包含资料摘录。升级前未持久化的旧问答无法恢复。
- 连接建立失败或 HTTP 429、500、502、503、504、529 时最多重试两次，间隔 0.8 秒和 1.6 秒。读取中断、取消或最终失败不提交这轮问答。默认超时 120 秒。密钥只在打开模型客户端时检查。
- 程序内使用 `chat, err := cfg.OpenChat()`，然后调用 `result, err := chat.Handle(ctx, msg)`，从 `result.Reply` 读取回复。Chat 自带会话管理器，同一路径只打开一个实例。
- 无密钥时可运行 `go test ./core -run '^TestChat$' -v`，使用本地模拟接口验证调用链。

## 第五步 · 人设与长期记忆

[人设与记忆模块](core/persona.go) 在每次提问前从本地文件组装系统提示。OpenAI 兼容接口使用第一条 `system` 消息，Claude 使用顶层 `system` 字段。修改 Markdown 后下一次提问生效，不必重启。

需要自定义表达方式时，在本地创建 `data/SOUL.md`。文件内容会发给所选模型服务，请勿写入密钥。留空时仍可正常使用。

```sh
mkdir -p data/memory/owner
touch data/SOUL.md
go run ./cmd/chat -channel qq -user 7
```

| 默认路径 | 用途和发送范围 |
| --- | --- |
| `data/SOUL.md` | 所有获准会话共用的人设和表达习惯 |
| `data/memory/*.md` | 所有获准会话共享的背景知识，包含群聊 |
| `data/memory/owner/*.md` | 仅 `owner_qq` 中登记的主人私聊。多位主人共用，额外的完整权限用户不能读取 |
| `data/memory/users/*.json` | 由私聊命令维护，按渠道、私聊权限角色和用户 ID 分开保存 |

公共目录仅加载顶层普通 Markdown 文件，按文件名排序。若 `memory_dir` 指向单个文件，则只加载该文件作为公共记忆，私有目录和自动记录置于文件名追加 `.d` 的目录。配置中的 `soul_path` 和 `memory_dir` 相对于配置文件目录解析，支持 `~/`。环境变量 `HAJIMI_SOUL_PATH` 和 `HAJIMI_MEMORY_DIR` 可覆盖这两项，设为空字符串关闭对应功能。

在同一私聊中依次输入下面的消息。第二次使用相同名称会更新内容。退出再用同一身份启动，保存的偏好仍然有效。

```text
/a remember 称呼 小林
/a remember 代码偏好 优先使用 Go，先给最小示例
/a new 我喜欢怎么学代码？
/a forget 代码偏好
```

- 名称不能包含空白，内容可以。保存与删除命令只操作本地记忆，不发送给模型、不进入会话预览、不计入问答次数。群聊拒绝这两条命令。普通对话不会自动转为长期记忆。
- 记忆以明文保存。后续提问会把适用的内容发送给所选模型服务，不要存放密码或密钥。终端的 `-user` 是模拟身份，不能用作登录认证。
- 删除会移除后续系统提示中的对应条目，无法撤销已发送的请求。若历史问答中也出现过相同内容，用 `/a new` 开始新会话可避免继续携带旧问答。

## 第六步 · Agent 任务调度

[调度器](core/scheduler.go) 按渠道和聊天分别工作，同一群内共享一个前台任务。运行 `go run ./cmd/chat -channel qq -user 7` 后，等待模型时可继续输入。

| 输入 | 行为 |
| --- | --- |
| 普通问题、`/a queue 问题` | 前台空闲时立即执行。忙时普通问题先按第七步判断，明确要求排队的消息按到达顺序等待，轮到时使用当时的当前会话 |
| `/a status` | 直接查看前台任务编号、发起人、耗时、摘要，以及排队、旁支、后台数量 |
| `/a stop` 或 Ctrl+C | 请求取消前台 HTTP 调用，保留队列。已取消的回复不写入会话 |
| `/a stop 新问题` | 停止前台后优先处理新问题，再继续原队列 |
| `/a fork 问题` | 从最近问答和当前任务摘要发起一次独立请求，不修改主会话。每个聊天同时最多一个旁支 |
| `/a takeover 新问题` | 原任务在后台继续，新的前台请求携带已有问答，成功后建立新会话。原任务完成后单独返回，更新原会话或另存为历史会话 |
| `/a jobs` | 查看本聊天中自己转到后台的运行任务，完整权限用户可查看本聊天的全部后台任务 |

例如先输入一个耗时问题，再发 `/a status` 查看状态。如果希望它继续完成，同时处理另一件事，可以输入 `/a takeover 帮我列一份会议提纲`。后台回复带有「后台 #编号」标记。任务编号仅在本次进程的当前聊天内有效，切换会话请使用 `/a ls` 显示的会话编号。

- 只有前台任务发起人或完整权限用户能停止或接管它。会话切换和个人记忆修改也遵循排队顺序。显式命令优先于普通消息的意图识别。
- 现有 HTTP 接口没有中间执行轨迹，状态只反映本地调度。取消请求无法保证远端停止计算。任务和队列仅保存在内存中，交互模式下 `/exit` 取消未完成的任务，管道输入结束时等待已提交任务完成。
- `chat.Handle(ctx, msg)` 等待最终结果。`done := chat.Submit(ctx, msg)` 登记后立即返回，调用方可先提交其他命令，再用 `r := <-done` 读取唯一结果，包括 `r.Reply`、`r.TaskID`、`r.Background` 和 `r.Err`。传入的上下文应持续到任务结束。
- 无需真实密钥即可运行 `go test -race ./core -run TestScheduler -v`，通过本地 HTTP 服务验证调度。

## 第七步 · 智能意图路由

[路由规则](core/router.go) 在同一聊天已有前台任务时生效。通过 `LoadConfig` 启动时默认开启，在 `hajimi.toml` 顶层设 `router_enabled = false` 后重启可恢复普通消息一律排队的行为。直接构造 `core.Config` 时需设置 `RouterEnabled: true`。

| 任务运行时输入 | 处理方式 |
| --- | --- |
| 等你做完再写小结 | 排队，轮到时使用当前会话 |
| 现在做到哪里了？ | 开旁支，用任务摘要和耗时回答。已有旁支时直接显示本地状态 |
| 顺便问一下，什么是协程？ | 用旁支单独回答，不写入主会话。旁支已占用则排队 |
| 先停一下 | 请求取消当前任务，不另发模型请求 |
| 等一下，改用 Go | 同一人纠偏时取消旧请求，把原始问题和新要求合并后优先重跑 |
| 这个先放后台，帮我写提纲 | 原任务继续运行，前台只接收新的提纲请求和已有问答 |

- 规则在本地运行，不会单独发送一份路由请求。旁支回答、纠偏重跑和接管新问题仍会调用模型。没有实时执行轨迹时，使用 `/a status` 可直接查询本地状态。
- 控制语句建议使用表中的中文表达，动作和新问题用逗号隔开。匹配不到的普通消息保留原文排队。只有发起人或完整权限用户可以停止或接管任务。误匹配时可用 `/a queue 原文` 明确指定排队。
- 前台空闲时普通消息直接作为提问。会话切换、记忆操作和已有的显式命令不会重新分类。运行 `go test -race ./core -run TestIntentRouting -v` 可在本地模拟服务上验证。

## 第八步 · QQ 通道

沿用 [上游原版](https://github.com/majmadoka/madoka/tree/0e4a289a65b7478e10106e1fafceaacd25996951/src/channel/qq) 的 Kovi 0.13.5 和 kovi-onebot 0.13.2。[Rust 入口](channels/src/main.rs) 通过子进程管道把带编号的 QQ 事件交给 [Go 核心](cmd/im-core/main.go)。Go 处理权限、会话、调度和模型请求。回复目标由原始 QQ 事件确定。进程内保留最近 512 个事件标识去重。OneBot 连接关闭时程序退出。

## 第九步 · QQ 联调

### 用主人私聊管理权限

将管理员完整 QQ 号写入 `owner_qq`。设置 `managed_groups = true` 后，群聊只使用私聊管理的名单，初始为空，主人也受限制。已开启群使用群上下文，`[proactive_reply].enabled = true` 时也允许主动插话。默认最多保留最近 15 条背景消息，合计不超过 3000 字符，这些内容可能随请求发送给模型。

| 主人私聊命令 | 效果 |
| --- | --- |
| `/a 管理` | 查看管理命令 |
| `/a 开启群 群号`、`/a 关闭群 群号` | 允许或停止这个群的回复，关闭时清除群背景缓存 |
| `/a 群列表` | 查看已开启的群 |
| `/a 拉黑 QQ号`、`/a 解除拉黑 QQ号`、`/a 黑名单` | 管理机器人忽略的发信人，覆盖私聊和群聊，不修改 QQ 好友关系 |

这些命令可省略 `/a `。管理名单与会话索引一起保存在 `state_path`，重启后恢复。配置文件中的 `ignored_users` 仍需手动修改。若希望只有主人私聊能用只读文件工具，请同时设置 `[tools]` 下的 `enabled = true` 和 `owner_only = true`，把可供模型使用的资料放入 `data/tools/owner/`。

在项目根目录执行。需要 Go 1.25.5、Rust 2024、Make、Python 3.11 或更高版本。

```sh
make bot
make qq-init
```

初始化会生成私有的 `kovi.conf.toml` 和 `data/llbot-onebot.json`，已有配置会保留。两份文件含同一个 WebSocket 令牌，别发给别人。Kovi 读取当前工作目录的配置。可选的 [插件过滤模板](kovi.plugin.example.toml) 可复制为 `kovi.plugin.toml`。业务权限请在 `hajimi.toml` 中设置，Kovi 的 main_admin 不授予 Go 主人权限。

### 用真实 QQ 号验证

1. 准备一个兼容 [OneBot v11 正向 WebSocket](https://github.com/botuniverse/onebot-11/blob/master/communication/ws.md) 的服务端。例如使用第三方 [LLBot 桌面版](https://luckylillia.com/guide/choice_install) 时，先打开 [本机管理页](http://127.0.0.1:3080/)，按界面设置管理密码。使用独立测试号，自行判断是否信任 NTQQ 协议及 OneBot 11 插件，在本机完成插件授权和 QQ 登录。
2. 按 [LLBot 接入说明](https://luckylillia.com/guide/develop) 在 OneBot 11 添加 **WebSocket 正向**，仅监听 `127.0.0.1:3001`，消息格式选数组。参照 [插件配置格式](https://luckylillia.com/guide/config_file)，把 `data/llbot-onebot.json` 中的连接参数填入插件。该文件只包含插件的连接配置，不能覆盖整个 plugins.json。WebSocket 令牌、管理密码、NTQQ 授权令牌三者分别设置。
3. 在项目根目录按顺序执行下列命令。前两个命令不需要模型密钥，也不会回发消息。

```sh
./bin/hajimi --probe
./bin/hajimi --listen
```

- `--probe` 调用 `get_login_info`，核对 QQ 尾号。连接失败请检查服务端的正向 WS 开关、端口及令牌。模板选用根路径 `/` 和 `all_in_one = true`，避免该版驱动分离模式的 `//api` 和 `//event` 路径。
- `--listen` 在 60 秒内等待另一账号私聊发送 `/a status`。只确认收到该命令，不写会话、不调用模型。机器人自己发出的消息会被忽略。
- **测试回发** 时配置模型密钥，再执行以下命令。将数字替换成发信人的 QQ 号。测试模式仅允许该人的私聊，单独保存会话索引，禁用群聊、人设、记忆和工具。输入 `/a status` 验证回发，发送普通文字验证模型。按 Ctrl+C 停止。

```sh
./bin/hajimi --check
HAJIMI_TEST_QQ=123456789 ./bin/hajimi
```

`--check` 仅检查本地文件和模型配置。正式启动前将 [模板](hajimi.example.toml) 复制为 `hajimi.toml` 并设置访问名单。**普通模式的空白名单允许全部**。只希望开启私聊时可将 `allowed_groups` 设为 `[0]`，主人和完整权限用户仍会绕过名单。请勿让多个进程同时写入同一会话文件。

### 不使用真实账号复现联调

```sh
python3 -m venv .venv
.venv/bin/python -m pip install websockets==15.0.1
make qq-smoke
```

[本地脚本](scripts/qq_smoke.py) 在临时目录启动模拟 OneBot、模型和实际 Rust、Go 进程，检查登录查询、只收模式、合并、撤回、群上下文、附件、工具调用与会话文件。无需真实密钥。

## 第十至十三步 · 消息、附件、群聊和工具

- [消息合并](core/qq.go) 按聊天和发言人分开计时，默认文本 2 秒、媒体 4.5 秒，群内分别最多 1.2 秒、2.5 秒。忙时控制指令立即进入调度器。私聊支持 OneBot 输入状态通知。收到撤回通知时移除等待中的相应消息，合并请求已发出则尝试取消整轮，无法收回已经发送至外部的数据。
- [附件](core/media.go) 通过 Kovi 按需获取。每轮最多 6 个、共 20 MiB。支持 Base64 和指定腾讯 HTTPS 域名，忽略本机文件路径。腾讯 NTQQ 图片支持 `multimedia.nt.qq.com.cn`。图片通过多模态接口传入。GIF、动态 WebP 和 APNG 在文档容器中按时间顺序等距取最多 6 帧，合成带编号的 PNG 供识图。提取失败时沿用原图。DeepSeek 的 PDF 通过文档沙箱提取文字，其他后端使用多模态输入，文本最多 64,000 字节。语音优先调用 QQ 的 `fetch_ptt_text`，无转写时尝试 `get_record`，需要兼容音频输入的 OpenAI 模型。实际能力取决于 OneBot 服务端和模型。Office 文档和 DeepSeek PDF 需要先用 Docker 或 Podman 构建 `hajimi-doc-sandbox:v1` 原版离线提取器（Docker 可用 `make doc-sandbox`），失败时拒绝处理，不在宿主机直接解析。
- 群内 @ 或引用机器人可提问，群内命令需 @。名单管理模式只缓存已开启群的旁观消息，静态模式只缓存 `group_context_groups` 中的群，默认最近 15 条、最多 3000 字符。这些消息会随群问题发给模型。主动回复需额外打开 `[proactive_reply].enabled` ，静态模式还要在 `groups` 列出相同群号。沿用上游的频率概率公式，忙时跳过，过时取消。主动回复不调用工具，不推进主会话。
- [Agent 工具](core/tools.go) 默认关闭。开启 `[tools].enabled` 后支持查询时间、列目录、读文本。将可共享资料放入 `data/tools/public/`，`data/tools/owner/` 仅限主人私聊。只读文件访问以独立的 Go `os.Root` 为边界，拒绝符号链接、隐藏路径、越界访问和大于 32 KiB 的文件。工具结果会发给模型，默认最多 3 轮。工具不能执行系统命令或写文件，联网由单独的用户命令触发。
