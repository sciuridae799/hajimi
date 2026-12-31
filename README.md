# Hajimi Go

Hajimi 是一个支持 QQ 私聊和群聊的助手。Go 核心负责权限、会话、工具和后台任务，Rust 通道通过 OneBot v11 收发消息。

**已经接入 QQ 的用户**可以私聊发送 `菜单`，或在群里从成员列表 @ 机器人后发送 `菜单`。更多用法见 [哈基米使用指南](哈基米%20使用指南.md)。

## 首次运行

准备 Go 1.25.5、支持 Rust 2024 的工具链、Make 和 Python 3.11 或更高版本。在项目根目录运行以下命令。

```sh
cp -n hajimi.example.toml hajimi.toml
make bot
make qq-init
```

1. 参照[配置模板](hajimi.example.toml)填写 `owner_qq`、`allowed_users` 和 `allowed_groups`。**普通模式下，空名单允许所有人或所有群。** 仅开放私聊时设置 `allowed_groups = [0]`。
2. 选择模型后端并设置相应的环境变量，如 `OPENAI_API_KEY`、`DEEPSEEK_API_KEY` 或 `ANTHROPIC_API_KEY`。模型服务会收到本轮问题以及适用的历史、人设和记忆，调用可能计费。
3. 按[通道联调说明](docs/development.md#qq-联调)配置本机 OneBot 网关。运行 `./bin/hajimi --check` 检查配置，运行 `./bin/hajimi --probe` 检查连接。确认权限后运行 `./bin/hajimi`。

真实账号、密钥、个人设定和会话请保存在本地。初始化生成的 `kovi.conf.toml` 与 `data/llbot-onebot.json` 含连接令牌，请勿分享。

## 通过私聊调整说话风格

启用工具并使用支持工具调用的模型后，`owner_qq` 中的主人可以在 QQ 好友私聊里直接说“以后先说结论，细节按需要展开”。默认对私聊和群聊都生效。也可以明确说“只跟我私聊时”“只在群里”或“对普通群友”。仅本次的要求不会写入长期设置。群聊、临时会话和普通用户不能改这些偏好。

可以私聊询问当前说话偏好、撤销上一次风格调整或恢复默认。以保存回执为准。偏好和上一次修改前的版本保存在本地会话文件里，重启后保留。回复条数随内容变化，普通换行仍可能分开发送。

## 检索和每日背景

启用工具并使用 DeepSeek 时，普通 QQ 文字对话默认先由模型判断是否需要检索。自动查询优先使用梗 Wiki 和公开文字网页。问候等无需外部信息的消息可跳过检索，也可以明确说“不要联网”。查询会将公开关键词发给相应服务，可能增加响应时间和费用。

热搜、每日简报和口碑榜需要另行运行 [60s 热点服务](docker/60s/)。服务在本机 `127.0.0.1:14399` 可用后，为机器人进程设置 `HAJIMI_FEEDS=1` 并重启。可以先问“知乎热榜前三是什么”，再问“第二条的链接呢”。

运行 `python3 scripts/daily_topics.py` 可更新近三个月的梗吧月榜和当年年榜，每榜 30 条，重复词条合并。另从中新网和 IT 之家选取 10 条新闻标题。未安装采集任务也能聊天。

在 macOS 上用 `python3 scripts/daily_topics.py --install` 注册每天 08:30 的更新任务。若机器人在服务器上，可加 `--sync-to SSH别名`，将公开资料同步到服务器的 `~/mon3tr/data/daily-topics.json`。需要已配置免交互 SSH 登录。

## 群聊与管理权限

在模板中按需开启 `interactions.mentions` 和 `interactions.poke`。管理员可以在已授权的群内 @ 机器人点名或戳一位群友，重名时需进一步指定目标。普通群友不能指挥机器人点名或戳其他人。

管理员在好友私聊中用自然语言要求代发、修改群白名单、拉黑或审批时，先预览，再于 3 分钟内回复一次性确认码。原有 `/a` 命令保留各自的执行方式。启用 `managed_groups` 时，可用 `managed_group_defaults` 设置白名单群默认的成员和文件查询、玩梗及双轨语音。

## 文档

| 任务 | 入口 |
|---|---|
| 接入模型、切换运行时、设置单聊偏好 | [模型与运行时](docs/runtime-notes.md) |
| 管理会话、后台任务、任务恢复 | [会话与后台](docs/jobs-notes.md) |
| 查看记忆范围与隔离规则 | [长期记忆](docs/memory-notes.md) |
| 处理链接、语音、文件和图片 | [平台与附件](docs/media-notes.md) |
| 阅读实现说明、运行本地模拟测试 | [开发与联调](docs/development.md) |
| 回放模拟群聊、比较工具选择与接梗效果 | [QQ 对话评测](evaluations/qq/replay/README.md) |
| 查看 Linux 用户服务和升级脚本 | [服务脚本](scripts/server/) |

[MIT 许可证](LICENSE)
