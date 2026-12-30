# 哈基米 的模型与外部运行时

真实运行时需要单独配置。

## QQ 用法

- 管理员发 `/a model` 或 `/a 模型列表` 查看当前服务返回的模型。掉线会显示当前模型。模型能列出，不代表该聊天有权切换。
- 管理员私聊发 `/a 路由建议 等现在这件事做完再回答我`。只把命令后的文本交给指定 HTTP 模型分类，回复建议命令，不能改变队列或执行操作。启用自动分流后，分类结果仍需通过调度检查。其他群友的消息只可排队或插问。

## 配置

管理员用 `/a model switch 型号` 在 `selectable_models` 中选择，`/a model switch default` 只清除当前聊天的覆盖值。群设置与群内切换共用记录。定时关心和群内发起的私人资料查询沿用管理员私聊的 HTTP 模型，无法取得时跳过或提示失败。

HTTP 对话每轮带完整人设。能续接会话的外部驱动可改用轻量人设。人设轻量版用 `soul_light_path` 指定，也可设置 `HAJIMI_SOUL_LIGHT_PATH`。留空先查同目录的 `SOUL_LIGHT.md`，再兼容不早于完整版的 `SOUL.light.md`。`soul_refresh_turns` 或 `HAJIMI_SOUL_REFRESH_TURNS` 默认 0，仅关闭定期刷新。新会话、人设或相关记忆文件变更、检测到压缩时仍重新加载。需要每 6 轮刷新可填 6。

把要用的字段合入现有 TOML 表。以下为示意，避免重复定义已经存在的表。

```toml
[deepseek]
stream = true
connect_timeout_secs = 15
max_idle_per_host = 8
# proxy_url = "http://127.0.0.1:7890"

[claude]
api_version = "2023-06-01"
prompt_cache = true

[runtime]
router_timeout_secs = 8
skills_dir = "data/skills"
owner_skills = []
guest_skills = []

[runtime.owner]
backend = "deepseek_api"
model = "deepseek-flash"

[runtime.group]
model = "deepseek-flash"

[runtime.guest]
model = "deepseek-flash"

[runtime.side]
model = "deepseek-flash"

[runtime.proactive]
model = "deepseek-flash"

[runtime.router]
backend = "deepseek_api"
model = "deepseek-flash"

[runtime.codex]
enabled = false
bin = "/usr/local/bin/codex"
timeout_secs = 120
guest = false
pass_api_key = false
owner_commands = []
guest_commands = []
owner_output = false
skill_files = []
```

- 默认主人权限限管理员私聊。群内仍按群选模型，AGY 主人工作区有单独的授权条件。普通任务使用当前会话和角色的模型配置，旁支和主动插话可独立选择。未设置的角色继承全局设置，旁支或主动配置只填型号时使用全局后端。独立路由建议限 HTTP。
- 兼容顶层 `side_model` 和 `proxy_url`。HTTP 服务可单独设置 `proxy_url`，显式留空时不继承顶层代理。原版 `[codex]` 和 `[claude_acp]` 仅兼容 `model`、`timeout_secs` 和 `idle_timeout_secs`，本版同名设置优先。旧表里的命令及权限字段会报错，需复核后在对应 runtime 表中单独配置。
- HTTP 可选 `deepseek_api`、`openai_api`、`claude_api`。只有模型请求使用这些连接池和代理，公开网页和 QQ 媒体沿用原有网络约束。流式响应聚合后再发 QQ。中途断开不会自动重放模型输出或未完成的工具调用。
- 外部后端名及表名分别为 `codex_app_server` 配 `[runtime.codex]`、`claude_acp` 配 `[runtime.acp]`、`agy_acp` 配 `[runtime.agy]`。需安装各自的 codex、claude-agent-acp 或 agy，配置绝对路径，显式打开 enabled 并绑定到角色。默认按后端及聊天使用独立 HOME，位于状态文件旁的 `runtime/<后端>/<聊天键>/`。需要在对应 HOME 里独立完成授权，或在相关客户端支持时显式打开 pass_api_key，只继承本后端的 OPENAI_API_KEY、ANTHROPIC_API_KEY 或 GEMINI_API_KEY。仅在下文明确开启 AGY 主人模式或钥匙串关联时使用对应的本机环境。agy 使用上游的 `-p` 传参，须考虑同机进程参数的可见性。
- CLI 默认拒绝访客和群聊。独立 HOME 与协议审批不能代替操作系统沙箱。在打开 guest 前应配合受限账户或容器启动器隔离宿主文件。除下文 AGY 访客规则外，默认只同步授权技能的 `SKILL.md`，可在对应驱动表用 `skill_files = ["demo/references/guide.md"]` 加入该角色已授权技能下的 Markdown 或文本资料。不会复制可执行脚本。
- `owner_commands`、`guest_commands` 按完整命令匹配，默认不放行。只有主对话可用，旁支、分类、主动插话和独立后台任务均不授予此权限。`owner_output` 仅允许管理员私聊在当轮 `output/` 生成文件，成功后保存到该会话的 `outputs/turn-…`。这些选项需要重启，仅作用于驱动提交的审批请求。请只配置受信任的本机命令。
- AGY 的 `recovery_bin` 默认为空。仅在管理员私聊、尚未产生工作步骤、收到指定连接失败时，允许调用配置的绝对路径并重试一次。选配 `runtime/scripts/agy-net-recover.py` 来自上游，依赖 Python 3、Mihomo 控制器、专用密钥文件和对应代理组。它会影响外部代理状态，当前未配置。守卫 `core/pretool_guard.py` 随程序编译，以受限模式启动 agy 时自动安装到独立 HOME，默认仅允许读取本轮技能文本和图片。

## 在 Mac 上运行 AGY

需要能访问模型服务的电脑。QQ 网关与模型进程可以分开部署。如果服务器能连 QQ，但不能访问 AGY，保留现有 OneBot 网关，由 Mac 通过已有 SSH 连接的本地转发接入网关。把 Mac 的 `kovi.conf.toml` 指向转发到的 `127.0.0.1` 端口，令牌需与网关一致。服务器完全无法连 QQ 时，网关也要运行在联网机器上。切换前避免两个回复进程同时消费同一账号的事件。Mac 睡眠、离线或隧道中断期间不能回复。

1. 在终端运行 `~/.local/bin/agy --version` 和 `~/.local/bin/agy models`。若提示未登录，运行 `~/.local/bin/agy login`，在本机完成账户授权。不要把令牌发到聊天里。
2. 从 [Mac 示例](examples/agy-mac.example.toml) 复制一份到项目根目录，命名为 `hajimi.agy.toml`。填写自己的 `owner_qq` 和工作目录。示例使用独立会话文件，普通用户与群默认关闭。已有配置可直接合并需要的字段。
3. 在项目根目录用以下命令检查。第二条会连接 QQ，确认只保留一个回复进程时再启动。若重新用 `make bot` 构建，启动路径对应 `./bin/hajimi`。

```sh
HAJIMI_CONFIG="$PWD/hajimi.agy.toml" ./bin/agy-mac/hajimi --check
HAJIMI_CONFIG="$PWD/hajimi.agy.toml" ./bin/agy-mac/hajimi
```

| 使用者 | 工作目录和权限 |
|---|---|
| 主人私聊 | 设置 `owner_mode` 和 `owner_cwd` 后，普通对话使用本机 HOME 和登录环境。不会改写桌面 hooks 或技能清单。示例为 `plan`，另支持 `default`、`auto`、`accept-edits`。原作者示例 `bypass` 跳过工具确认，可能读写当前系统用户有权访问的文件，工作目录不构成沙箱。 |
| 其他完整权限号码 | 原有 QQ 权限保留。只有同时设置 `agy_trust_full_access = true`，才把 `full_access_qq` 也视作 AGY 主人。 |
| 主人在群里 | 默认按访客处理。要使用主人工作区，须启用主人模式，把已授权群号写入 `agy_owner_groups`，并在群里 @ 机器人发 `/a 问题`。只接受不带附件和引用的普通提问。每次独立执行，不接续群会话、不读群背景，答案会发在群里。请勿在群里请求敏感内容。 |
| 普通群友和访客 | 需要 `runtime.agy.guest = true`，先核对群和私聊名单。受限进程使用 `guest_cwd` 和按聊天分开的 HOME。使用 `GUEST_SKILL.md` 优先于 `SKILL.md`，只自动附带 `references/` 下的普通文本和 Markdown 文件。空回复且工具被拒时，只在原会话改用只读方式再试一次。 |
| 路由、主动插话、旁支和任务组 | 不使用主人桌面模式。自动分流用独立 JSON 请求，禁用工具。没有独立认证时，分类可能不可用，保留原有规则和排队路径。 |

未指定 `owner_mode` 时保留原有隔离、命令白名单和输出目录规则。桌面模式的模型和工具权限由本机 AGY 管理，原有 `owner_commands`、`owner_output` 不限制此模式。AGY 1.6.6 可启用 `agy_no_server`，使用每个进程自己的内嵌服务。修改身份、模式、目录、授权开关后重启生效。

访客、独立群任务和分流默认不能继承主人的 HOME。若配置了 `guest_home`，各自使用该目录下的独立子目录。可在对应 HOME 单独授权。仅 macOS 可显式启用 `agy_guest_keychain`，仿照快照把本机 `Library/Keychains` 链接进专用的 `mac-auth` 子目录。这个选项会让受限进程看到本机钥匙串目录，不能保证登录成功或实现账号隔离。关闭后不再选用该目录，保留已创建的链接和会话文件。真实群聊建议保持关闭，并用独立系统账户或受限启动器。

### 聊天中按需调用工具

在已有配置的 `[tools]` 中合并 [Mac 示例](examples/agy-mac.example.toml) 的字段，重启生效。不要重复添加表。示例关闭访客，保留桌面 `plan` 模式。模型决定是否调用工具，核心根据当前 QQ 事件判定范围。AGY 需能执行本轮命令和 Python 3。临时 qqscope 只连接本机 Unix 套接字，结束后删除。无需把 QQ 令牌、登录文件或常驻服务地址交给模型。模型会收到授权查询的结果，外部模型依然需要网络。

| 可以直接说的话 | 执行范围 |
|---|---|
| 这个群昨天讨论的花期是什么？ | 开启工具和本群背景后，查本群历史。成员及文件另受群授权名单限制。 |
| 找出笔记里的花期，保存为花期.md | 主人私聊启用 `owner_documents` 后，允许新建 `工具根/owner/generated/花期.md`。只接受本轮指定的单个 .md 或 .txt 名称，不覆盖已有文件。 |
| 帮我后台整理群42的讨论 | 主人私聊启用 `background_tasks` 后，按原话提交一次。只能读已授权群。开启 `[jobs] wakeup = true` 可私聊接收报告。 |
| 给我画一张海边的花园 | AGY 开启 `agy_images` 后可用原生 generate_image，回复需带本轮会话生成的图片路径标签。仅回传一张不超过 5 MiB 的新图片。访客另需开启 `features.guest_images`、名单授权和冷却检查。原有 /a 绘图仍使用单独配置的 HTTPS 服务。 |
| 帮我核对这条新闻里的公开说法 | 受限 AGY 可用原生 search_web 搜索公开短词。公开网页可用 read_page 阅读本轮明确给出的无查询参数链接。平台分享沿用现有读取器。 |

`owner_documents`、`background_tasks`、`agy_images` 在现有配置中默认关闭。HTTP 模型可复用保存文档、后台任务和已配置的 HTTPS 绘图服务。新开关限制的是机器人提供的工具。使用主人桌面模式时，AGY 自带的文件和命令权限仍由本机模式决定，不能靠这些开关限制桌面本身。主人名单群中的独立高权限任务继续与普通群工具隔离。

启用 `background_tasks` 时，AGY 后台进程使用访客根目录下的 `background-主人号码` 独立 HOME，未配置访客根目录时位于状态文件旁的 `runtime/agy_acp/`。不复用聊天线程。需在这个环境单独获得模型授权，或按运行时配置显式提供凭据。后台模型不能自行创建二级任务、发群消息或审批。服务器无法访问外网时，在能访问服务的 Mac 上运行，当前没有从服务器自动转发到 Mac 的中继。

## 本地快照兼容项

保留 哈基米 的主配置，只合并需要的字段。原作者整份配置里的工作目录、审批策略和 Telegram 表不能直接导入。顶层 `default_model`、`group_default_model`、`guest_default_model` 可指定全局、群聊、访客的型号。分角色表里已指定的型号优先。独立分类可用 `router_backend`、`router_model` 和 `router_timeout_secs`。若指定 `router_api_url`，请填写完整请求地址并单独设置 `router_api_key`。

`peers_dir` 默认指向配置旁的 `data/peers`。下面是一份 `group_100000001.toml` 示例。群号替换为已授权的群。私聊用 `private_用户号.toml`。

```toml
short_bubble = true
voice_mode = "text_only"
group_context_limit = 12
group_context_max_chars = 2400
group_forward_threshold = 200
system_prompt = "先答问题，再给必要依据。"
# system_prompt_path = "group-note.md"
banter = false

[proactive_reply]
enabled = false
frequency = 200
context_messages = 50
max_staleness = 20

[[join_rules]]
name = "交给管理员确认"
action = "hold"
notify_owners = false
```

- 私聊的 `short_bubble` 与 `ignored` 也作用于群聊，群档案可以覆盖短气泡偏好。`ignored = false` 不解除主名单或运行中设置的屏蔽。语音可选 `dual`、`text_only`、`native_only`，实际原声能力取决于后端。档案里的提示文件限在档案目录内，文件内容在前，行内提示在后。
- 同一字段优先用原有分目录档案 `group/群号.toml` 或 `private/用户号.toml`。管理员已切换的群型号优先于平铺档案的 `model`。平铺档案写入中出现语法错误时沿用上次有效偏好，暂停按该档案自动审批。删除文件即取消覆盖。
- 普通群背景依次采用档案限额、主配置 `[group_context_limits]`、已开启群背景或托管群的默认值。单群设 0 后普通问答不带背景。平铺档案的插话另用 1 至 200 条消息，要求全局和档案均开启、群具备插话权限并启用玩梗。
- 入群申请先匹配群档案的 `[[join_rules]]`，后查主配置规则。快照格式 `[[group_join_rules]]` 默认匹配答案。动作可选 `hold`、`approve`、`reject`。后两者未设延时会立即尝试，实际审批需要 `features.approvals`，通知需要 `features.outbound`。另开 `features.owner_invites` 才能自动接受管理员对已授权群的邀请。上述权限默认关闭。
- 通过独立 HTTPS 服务为访客绘图需同时开启 `features.guest_images` 和 `features.external_images`，并配置 HTTPS 绘图地址、型号和密钥。仅限名单内私聊或明确开放的群内 @。按群或私聊分别保存冷却，顶层或档案的 `guest_image_gen_cooldown_secs` 默认 600，设 0 关闭冷却。请求一经提交，即使失败也会占用冷却。
- `guest_allowed_skills` 作为访客技能名单的后备，`guest_skills_source_dir` 仅覆盖访客读取目录。Codex 与 Claude ACP 可在各自的运行时表配置 `args` 和 `idle_timeout_secs`。CLI 空闲超时继承顶层 `stream_idle_timeout_secs`，工具执行时间不计入空闲。未指定总时限时沿用 120 秒，顶层 `timeout_secs = 0` 可取消继承的 CLI 总时限。管理员私聊开启 `jobs.progress` 后，`heartbeat_secs = 0` 只关闭周期提醒。

## 验证边界

| 编号 | 已完成 | 运行证据 |
|---|---|---|
| F04、G02 | 角色和后端选择、受控路由建议 | 本地 TOML 加载、管理员与群聊权限、分类结果和请求模型验证 |
| G01、G03、G05 | HTTP 模型目录，OpenAI 兼容流式工具调用，Claude SSE、版本头和缓存 | 本地 HTTP 服务回放，验证工具参数拼接、请求头、文本与中断拒绝 |
| G04、G11 | 临时错误退避、Retry-After、已知错误分类、连接池和后端代理 | 现有取消测试与构建通过。没有故意制造线上异常，也未实测代理 |
| G06–G09、H03–H05 | 三套子进程协议、线程续接、独立工作区、技能白名单、审批和守卫 | 本地真实启动协议替身，每种验证新建、续接和模型清单。检查未继承 DeepSeek 密钥、拒绝访客与越权审批、守卫读文件和清理工作区。另已使用真实 CLI 做无账号联调，详见下文 |
| G10 | 可选恢复脚本与一次重试 | 上游脚本自测验证代理候选切换和失败回滚，未触碰实际网络 |

运行 `go test ./core -run 'TestRoleAndAdvisory|TestStreamingModel|TestClaudeStream|TestExternalModelProtocols'` 和 `python3 -B runtime/scripts/agy-net-recover.py --self-test` 可复现离线回放。


## 主配置热更新

主配置采用只读快照。把完整 TOML 写到同目录的临时文件，确认权限仍是仅本人可读写，再原子替换原文件。下一轮处理消息时生效，不需要重启 Go 核心。已取得的快照保持不变。

| 可热更新 | 对应字段 |
|---|---|
| 短气泡、长文折叠、规则调度 | `short_bubble_qq`、`group_forward_default_threshold`、`[group_forward_thresholds]`、`router_enabled` |
| 消息合并等待 | `debounce_text_ms`、`debounce_media_ms`、`debounce_max_ms`、`debounce_typing_extend_ms`、`debounce_typing_max_ms` |
| 已开启 AGY 的访客技能名 | `guest_allowed_skills` 或 `runtime.guest_skills`，仅名单，目录变更需要重启 |
| 群背景 | `group_context_groups`、`[group_context_limits]`、`group_context_default_limit`、`group_context_max_chars` |
| 已开放群的插话频率和过期条件 | `proactive_reply.frequency`、`proactive_reply.max_staleness` |

修改账号、访问范围、工具权限、主动开关、外发权限、密钥、模型后端、代理、路径等其他字段时，整批在线变更会被拒绝。语法错误、文件缺失和越界设置也沿用上一份有效快照。日志只给出分类，避免打印配置值。管理员私聊管理的 QQ 名单与分群设置继续独立保存在原会话目录。

已用 `go test -race ./core -run TestLiveConfigAtomic` 验证并发读取和错误恢复。另用同一 Go 核心进程连续接收五轮本地合成私聊，依次测试默认、开启短气泡、混合权限变更、语法错误和合法关闭。实际短气泡标记为关、开、开、开、关。

## 升级回滚后的诊断

从部署根目录执行 `python3 scripts/server/rescue.py` 仅检查。升级回滚后服务仍不健康时，发布脚本会使用 `--repair`。诊断先核对绑定、文件权限、原有 QQ 权限、模型凭据变量和会话交接状态，然后运行本地配置检查和已绑定账号的只读 OneBot 探测。只有这些条件都通过，而且消息进程或连接缺失时，才允许尝试重启一次 mon3tr，五分钟内不重复操作。不会重启 SnowLuma，不修改授权，不覆盖会话，默认不调用外部代理。诊断结论写入对应回滚备份的 `diagnosis.txt`。

可选代理救援仅在常规重启失败后触发。需在发布进程环境显式设置 `HAJIMI_FAIL_AUTO_AGY=1` 和受信任的 `AGY_BIN` 绝对路径。程序只传固定故障说明，最多运行 180 秒，随后复查连接。外部程序以当前系统用户权限运行，需自行隔离可读文件和操作权限。

在开发目录运行 `python3 -B runtime/rescue_test.py` 可用临时文件和模拟服务验证错误分类、冷却、恢复及输出脱敏。已在 Mac 和服务器隔离目录通过。另用本机真实 Kovi、Go 核心和合成 OneBot 完成 `--check` 与 `--probe`，只调用了 `get_login_info`。没有制造生产故障。
