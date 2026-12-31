package core

import (
	"slices"
	"strings"
)

// 按当前聊天和配置生成 QQ 帮助，菜单查询不进入模型和会话历史。
func (q *QQ) help(msg Incoming, topic string) string {
	cfg := q.cfg.Live()
	name := strings.TrimSpace(cfg.BotName)
	if name == "" {
		name = "哈基米"
	}
	owner := !msg.IsGroup && slices.Contains(cfg.OwnerQQ, msg.UserID)
	memory := !msg.IsGroup && cfg.MemoryDir != ""
	files := owner && cfg.Tools.Enabled
	modelAdmin := slices.Contains(cfg.OwnerQQ, msg.UserID)
	header := name + " · "
	hint := "\n\n发「菜单」返回。"
	if msg.IsGroup {
		hint = "\n\n群里先从成员列表 @ 我，再发命令或「菜单」。"
	}
	if topic == "平台" || topic == "联网" {
		if feeds := cfg.feedHelp(); feeds != "" {
			header += feeds + "\n"
		}
	}
	switch topic {
	case "平台":
		if cfg.Features.ExternalImages && cfg.Features.ImageAPI != "" && cfg.Features.ImageModel != "" && cfg.drawingAllowed(msg) {
			header += "发 /a 绘图 加画面描述，描述会提交给绘图服务。\n"
		}
		if cfg.allowImageSearch(msg) {
			header += "想找公开图片可直接说「帮我找张熊猫照片」，我会按主题搜图。\n发 /a 搜图 并附一张图，搜图会将这张图提交给第三方。\n"
		}
		return header + `直接发小红书、B站、抖音或 X 公开分享链接。小红书和抖音图集可以连配图一起读。单纯分享时我也可能不接话。想问具体问题就和链接一起发，例如「第2张图写了什么」。只读文字可说「只看正文」。
/a 小红书 原文 链接
试试「帮我在B站搜 Go 教程」「真香是什么梗」「帮我抽帧 链接」。
/a 小红书 图片 1-3 链接
/a B站 评论 BV号，或 /a B站 弹幕 视频链接
/a 小红书 评论 链接（公开页可能只有评论数、点赞和收藏）
/a 知乎 原文 回答或专栏链接
/a 贴吧 原文 帖子链接（只读一楼）
以下功能实测受限，未确认能免登录读取正文。
/a 小红书 搜索 关键词（站内不可用时尝试 DeepSeek 公开搜索）
/a B站 动态 UID或动态链接
微博、小黑盒可发公开链接，读不到正文时仅展示可用的 QQ 卡片预览。
/a B站 搜索 关键词（站内不可用时使用 DeepSeek 搜索公开结果）
/a 梗 搜索 关键词，也可以用「详情」「最近」「热门」
/a 网页 原文 网址
/a 网页 分段 网址 40-80
/a 排版 <h1>你好</h1>
/a 仓库
遇到需要登录或验证的内容，可以改发截图。` + hint
	case "QQ":
		if !owner {
			if cfg.Tools.Enabled && msg.IsGroup && (q.groupDirectoryOwner(msg) || msg.profile.contextEnabled(cfg, msg.GroupID)) {
				header += "引用本群消息并 @ 我，可以结合它前后各 10 条发言回答。\n"
			}
			if cfg.Tools.Enabled && q.groupDirectoryOwner(msg) {
				if cfg.groupPrivateLookup(msg) {
					header += "用 /a 私人资料 问题 查专用目录，答案单独私发给你。\n"
				}
				return header + "当前群可直接问我谁在群里、人数、精华、群文件和历史。\n/a QQ 成员 [关键词]、群资料、精华、公告、荣誉、活跃、文件或下载 文件名\n" + "/a QQ 日报、补课、关系、考古 关键词、群梗 [关键词]。群内只给统计，原话请私聊查。\n跨群查询和管理操作请私聊。" + hint
			}
			if q.groupDirectoryMember(msg) {
				header += "可以问「本群有谁」「帮我找份群文件」「总结一下这份 PDF」。\n/a QQ 成员 [关键词]\n/a QQ 文件 [关键词]\n/a QQ 下载 文件名或编号　预览本群文件，结果群内可见。\n"
			}
			return header + "在群里引用消息，@ 我发 /a 回应 ✨ 或 /a 取消回应 ✨。也可以问「昨天群里讨论了什么」。\n/a 转交 需求描述　登记需求\n/a 转交 列表　查看自己在这里的进度" + hint
		}
		point := ""
		if cfg.Interactions.Mentions && len(cfg.OwnerQQ) == 1 {
			point = "已开启的群内 @ 我发 /a 点名 QQ号。可按群名片、昵称或排除你我后的唯一成员点名。一次一人，重名用号码。\n"
			if !cfg.Interactions.OwnerCommandOnly {
				point += "也可以在群内 @ 我直接说叫谁、戳谁。\n"
			}
		}
		return header + point + `管理员私聊
/a QQ 群、/a QQ 好友、/a QQ 用户 号码
/a QQ 头像 号码、/a QQ 头像 --group 群号 --size 640（可选 40、100、140、640）
/a QQ 成员 群号 关键词　可查昵称、群名片、头衔和号码
/a QQ 公告 群号、/a QQ 荣誉 群号、/a QQ 活跃 群号 [关键词]
活跃按最后发言排序，显示入群时间和等级。可加 --order asc、--limit 10、--offset 0。
/a QQ 日报 群号 昨天、/a QQ 补课 群号 2h、/a QQ 关系 群号 7d
/a QQ 考古 群号 关键词、/a QQ 群梗 群号 [关键词]，末尾加 --cache-only 只查已有记录。群内管理员省略群号，只显示统计，不摘录原话。
/a QQ 历史 群号 消息编号（编号可省略）
/a QQ 前后 消息编号　看本私聊中该消息前后各 10 条，也可以直接引用提问
/a QQ 同步 群号、/a QQ 搜索 群号 关键词
也可以说「看看群 123456 的成员」「搜索群 123456 消息 开会」。
/a QQ 搜索 群号 开会 --since 7d --sender 号码 --context 1 --sync
搜索会更新最新一页、按需向前翻。--cache-only 只查缓存。
/a QQ 缓存 群号　查看范围和通知条数
/a QQ 历史 群号 展开引用 展开转发 --depth 3
/a QQ 消息 群号 消息号 --cache-only
/a QQ 文件 群号 --all-folders --limit 10 --offset 0
/a QQ 精华 群号 -q 关键词 --since 7d --limit 10 --offset 0
可加「发言人 号码」「设置人 号码」或 --order asc。
/a QQ 清缓存 群号、/a QQ 消息 群号 消息编号（末尾可加「附件」）
/a QQ 文件 群号 --query 报价 --order size
/a QQ 下载 群号 文件名或编号
可说「帮我在群 123456 里找报价单」，15 分钟内在同一私聊接着问「再读第二份」。
/a 转交 列表、/a 转交 查看 编号
/a 转交 处理 编号 已完成 备注
/a 仓库 manual 搜索 短气泡
/a 贴纸管理 添加 名称（附一张图片）
/a 贴纸管理 标注 名称 使用场景
/a 生活 记录 内容、/a 生活 查询 关键词
/a 关心 开启 20:00 话题、/a 关心 状态、/a 关心 关闭
/a QQ 导出 群号或私聊 [参数]
成员、精华、群资料、好友、头像、文件、消息、转发可加 --json。灰字通知用 tip- 开头的编号，仅查本地。转发支持同步后的 res:资源号。导出数字关键词用 --query 618。
/a 申请` + cfg.ownerActionHelp() + hint
	case "会话":
		text := header + `📚 切换话题
/a 新会话 旅行计划
另开一段对话，从旅行计划聊起。

/a 会话列表 或 /a ls
列出最近 12 个会话和首条提问的摘要，星号标出当前会话。

/a 3
回到第 3 个会话。把 3 换成列表里的编号。`
		if msg.IsGroup {
			text += "\n本群共享会话，切换会影响全群。"
		}
		return text + "\n重启后可接着聊，近期问答会保存在本地。" + hint
	case "任务":
		text := header + `⏳ 我还在回答时
/a 状态 或 /a status　查看进度和队列
/a 停止 或 /a stop　停止当前任务
/a 后台 或 /a jobs　查看后台任务

/a 排队 再写一份摘要
等当前任务做完再写。

/a 插问 这个词怎么读
临时插问，不改变原对话。

/a 接管 先列提纲
带上原任务和进度，原任务在后台继续。`
		if owner {
			text += "\n\n/a 后台 启动 任务一 || 任务二\n/a 后台 启动 {\"标题\":\"调研\",\"并发\":2,\"汇总\":\"列出共识和分歧\"} 任务一 || 任务二\n计划可加「唤醒」指定完成后结合原会话继续回答，或加「通知群」填写已开启群号，只通知状态。\n/a 后台 恢复 编号\n/a 后台 续接 事项（服务器下次升级成功后执行一次）\n/a 后台 查看 编号、领取 编号、取消 编号\n/a 路由建议 问题（只给建议）"
		}
		if cfg.RouterEnabled {
			text += "\n\n也可以说「先停一下」或「顺便问一下，这个词怎么读」。"
		}
		if msg.IsGroup {
			text += "\n只有发起人或管理员能停止或接管当前任务。"
		}
		return text + hint
	case "记忆":
		if msg.IsGroup && cfg.MemoryDir != "" {
			return header + "本群只记录你直接对我说的称呼和偏好，按群和发言人分开。发「关闭自动记忆」暂停，/a 记忆管理 清空 删除你的本群记录。个人笔记和人物关系只在私聊使用。" + hint
		}
		if !memory {
			return header + "🧠 这里不能管理个人记忆。" + hint
		}
		return header + `🧠 记住我的偏好
/a 记住 称呼 小林
保存称呼，以后开新会话也能用。
/a 记忆搜索 称呼　查当前私聊可用的笔记。

/a 记住 称呼 小夏
同一个名称再存一次，会替换旧值。

/a 忘记 称呼
删除这条记忆。想同时换掉旧对话，请再发 /a new。

自动记忆从你主动说出的称呼、喜好和人物关系里提取。发「查看自动记忆」「关闭自动记忆」「开启自动记忆」管理。
/a 关系 小林
/a 记忆管理 删除 名称
/a 记忆管理 清空　只清自动记录

私聊会按问题查找相关记忆和常用偏好。选中的内容会发给模型。请别保存密码。` + hint
	case "模型":
		if !modelAdmin {
			return "只有管理员可以查看或切换模型。" + hint
		}
		return header + "⚙️ 模型\n/a model　查询当前模型和远端清单\n/a model switch 模型名　更改当前聊天\n/a model switch default　恢复默认\n可选型号 " + strings.Join(cfg.SelectableModels, "、") + hint
	case "群聊":
		text := header + `💬 群里怎么叫我
1. 输入 @，从成员列表点选我的 QQ 昵称。
2. 接着输入「帮我总结刚才的讨论」并发送。
3. 追问时可以直接引用我的回复。

/a 群状态　查看插话和折叠设置，型号仅管理员可查
/a 热词　查看近期群消息中的高频词

/a 回应 赞　引用一条群消息，支持 ✨、❤️ 和编号
问「昨天群里讨论了什么」，我可以按需查本群记录和引用。

请用 QQ 的提及功能。手打 @ 加名字可能只会发出普通文字。用 /a 命令时也要先 @ 我。`
		if cfg.ManagedGroups {
			text += "\n\n仅在管理员开启的群生效。群内会话共享，部分群聊内容会发给模型。"
			if cfg.Proactive.Enabled {
				text += "我偶尔也会主动插话，按需看本群近 5 分钟内的一张图片。"
			}
		}
		return text + hint
	case "联网":
		if cfg.Tools.Enabled && cfg.ModelBackend == "deepseek_api" {
			header += "公开搜索和查榜不用提供链接，想读指定帖子或网页时发链接。普通聊天也能查网页摘要。只提取本轮关键词，可以说「不要联网」。\n"
		}
		return header + `🌐 查公开资料
/a 搜索 Go 教程
列出网页摘要和链接。

/a 阅读 https://go.dev/ 这个网站有什么用
提取公开网页正文，再回答问题。

/a 调研 Go 的并发模型
对比搜索结果，标明读过的原文和摘要。

可以说「帮我联网查一下 Go 教程」「帮我调研 Go 的并发模型」。只用本条消息里的关键词或网址联网。搜索和调研会使用 DeepSeek 搜索额度。请勿提交私人链接。` + hint
	case "互动":
		return header + `🎨 QQ 互动
/a 表情 捂脸　单独发 QQ 原生表情，私聊也能用
/a 回应 赞　仅限群里引用一条消息并 @ 我，撤销用 /a 取消回应 赞
/a 戳我　只戳你本人
/a 贴纸　查看可用贴纸
/a 贴纸 开心　发一张图片
引用一条语音，发「转文字」直接看转写。独立音频最长 20 分钟，视频音轨 10 分钟。
/a 转交 需求描述　登记需求
/a 转交 列表　查看进度
也能说「发个比心表情包」「来张晚安贴纸」。

引用一条消息或附上合并转发，再让我总结。群里请先 @ 我。很长的群回复会按群设置合并转发。` + hint
	case "群设置":
		if owner && cfg.ManagedGroups {
			return header + "🔧 各群独立设置\n" + profileHelp + "\n频率越大，插话越少。频率或折叠设为 0 可单独关闭。" + hint
		}
	case "管理":
		if owner {
			text := header + "🔐 管理员私聊\n每次发一行，把数字换成实际号码。"
			if cfg.ManagedGroups {
				text += `

开启群 123456789
关闭群 123456789
群列表
群设置 123456789
帮助 群设置　调整人设、模型、插话、上下文、折叠`
				if cfg.Proactive.Enabled {
					text += "\n开启后允许回复和主动插话，部分群聊内容会发给模型。"
				}
			}
			text += `

拉黑 123456789
解除拉黑 123456789
黑名单
拉黑后我会忽略该用户的私聊和群消息，QQ 好友关系不变。`
			if files {
				text += "\n\n发「帮助 资料」了解如何读取文件。"
			}
			return text + hint
		}
	case "资料":
		if files {
			return header + `📂 读专用目录里的资料
可以直接这样问我

列出 owner/ 里的文件
读一下 owner/示例.txt，提炼三条要点
/a 任务 找出含报价的资料，计算合计并列出来源

把文件名换成目录中已有的文本文件。单个文件最多 32 KiB。我只能读取，内容会发给模型。请别放入密钥或密码。` + hint
		}
	}

	lines := []string{header + "👋 功能菜单"}
	if msg.IsGroup {
		lines = append(lines, "从成员列表 @ 我，再发问题或下面的命令。追问可以引用我的回复。", "本群共享会话，部分群聊内容会发给模型。")
	} else {
		lines = append(lines, "直接发消息就好。想聊两句、看笔记，或一起查个问题都行。", "试试「帮我写一份周末旅行清单」。")
	}
	lines = append(lines, "", "📌 常用命令", "/a new　换个话题", "/a ls　查看会话列表", "/a stop　停止当前任务",
		"", "想看例子？发下面任意一条短指令。", "📚「帮助 会话」切回旧话题", "⏳「帮助 任务」排队、插问、查进度")
	if msg.IsGroup && cfg.MemoryDir != "" {
		lines = append(lines, "「帮助 记忆」管理本群里自己的自动记忆")
	}
	if memory {
		lines = append(lines, "🧠「帮助 记忆」保存或删除偏好")
	}
	if modelAdmin {
		lines = append(lines, "⚙️「帮助 模型」查看、切换和恢复模型")
	}
	lines = append(lines, "「帮助 平台」小红书、B站、查梗、排版", "「帮助 QQ」消息回应和权限", "🌐「帮助 联网」搜索、阅读、调研", "🎨「帮助 互动」表情、戳一戳、贴纸", "💬「帮助 群聊」怎么 @ 我")
	if owner {
		lines = append(lines, "", "🔐「管理」开关群聊、管理黑名单")
		if files {
			lines = append(lines, "📂「帮助 资料」检索资料和多步任务")
		}
	}
	return strings.Join(lines, "\n")
}

func (cfg *Config) ownerActionHelp() string {
	var help string
	if cfg.Features.Approvals {
		help += "\n/a 审批 编号 同意（或拒绝）"
	}
	if cfg.Features.Outbound {
		help += "\n/a 代发 群 群号 内容、/a 代发 私聊 QQ号 内容"
	}
	if cfg.Features.Publish {
		help += "\n/a 发布　查看候选版本，核对后按提示确认。"
	}
	return help
}
