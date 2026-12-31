# QQ 对话评测

从 hajimi-go 根目录执行。Python 3.10 及以上，编译时使用项目现有的 Go 环境。评测程序单独编译。测试副本使用临时会话、模拟 QQ 事件和群资料，公开检索与模型请求会真实发生。不会把回复投递到 QQ。

## 先离线验证

```bash
bash evaluations/qq/run.sh replay list
bash evaluations/qq/run.sh replay check
```

check 在本地编译评测程序，再用模拟结果验证链接是否保留完整关键词，以及报告是否标出缺失的轮次。

## 真机回放

运行目录需要 data/SOUL.md、scripts/core/memescope 和服务所需脚本。榜单用服务器本机 14399 端口。与原有 model 评测共用环境变量 DEEPSEEK_API_KEY。

```bash
bash evaluations/qq/run.sh replay run --root "$BOT_ROOT" --suites slang \
  --only slang-001,slang-003 --rounds 3 --parallel 2 \
  --out ./replay-smoke
```

每次指定新的输出目录。单次请求失败会写入日志，后续对话和轮次继续执行。全部轮次结束后生成报告，有执行错误时命令返回非零退出码。

### 对比提示

默认的 full 对应当前源码，同时使用新版预查说明和回复提示。planner 在临时副本里还原旧版回复提示，baseline 同时还原预查和回复提示。改动见 experiment.json。要与当前版本比较，可使用上面的 replay-smoke 结果，再回放同一批用例。

```bash
bash evaluations/qq/run.sh replay build --profile baseline --binary /tmp/qq-baseline
bash evaluations/qq/run.sh replay run --binary /tmp/qq-baseline --root "$BOT_ROOT" \
  --suites slang --only slang-001,slang-003 --rounds 3 --parallel 2 \
  --out ./replay-baseline
bash evaluations/qq/run.sh replay report ./replay-baseline ./replay-smoke --out ./comparison
```

如需在 Linux amd64 主机执行，build 加 --linux。复制生成的二进制、同名 .profile.json 及 replay 文件夹，在远端以 python3 -B replay/bench.py 代替 bash evaluations/qq/run.sh replay。请勿将测试程序放进线上 bin 或发布目录。

### 复核和补测

打开 comparison/index.html。按版本、场景、用例编号或稳定性过滤，展开查看调用参数、预查判断、外部资料节选和同轮前文。人工选择通过、部分、失败或待核，填写理由，点击导出。浏览器不会自动保存。合并时核对输入、版本、回答和上下文，不沿用别次回答的结论。

```bash
bash evaluations/qq/run.sh replay report ./replay-smoke ./replay-candidate \
  --review ./review.json --out ./reviewed
bash evaluations/qq/run.sh replay run --root "$BOT_ROOT" --suites slang \
  --retry ./replay-smoke --rounds 1 --out ./retry-smoke
```

--retry 按组筛选空回复、未执行、前文中断或接口出错的会话，从头回放以保留历史。通过 --only 精确复测业务偏差。不要覆盖旧批次。复测输出应按批次单独比较。汇总会合并同版本同编号的重复记录。

## 用例和判定

cases 目录下每行一个 JSON 对象。同组共用会话，不同组隔离。每组最多 10 轮。as 的 owner、member、private 分别为群内机器人主人、普通群友、主人私聊。不要放真实 QQ 号、密钥、私密链接或操作类请求。外部内容会进入模型和本地报告。

| 用例集 | 检查内容 |
|---|---|
| slang | 同一短句在不同上文中的语气、变体、释义和真实饮料 |
| holdout | 未参与当前提示编辑的新句和相邻梗。下次调参前另留新题 |
| banter | 谐音、方言称呼、反讽和夸奖、群聊口语、游戏与社区、问梗义、字面用法、拒绝联网、上下文切换 |
| group | 公告、群历史、文件、成员、群统计、权限等，固定模拟数据见 testdata/flow_test.go |
| feeds | 23 个来源、跨榜、图片与追问。reuse 指向上一轮实际工具返回的原始排名 |
| quiet | 闲聊、翻译、引用和明确不调用的场景 |
| links | 正文、公开元数据、站内与网页搜索、受限链接 |
| dialog | 换人、改口、隔轮记忆、先查后问与平台切换 |

tool 检查是否选过目标工具，any 检查回答中是否包含预期值之一，exclude 检查受限值，均不证明整句事实正确。feeds 要求目标来源全部被调用并各自返回编号条目。images 默认为零。quiet 检查是否触发公开预查或显式工具，工具选择本身的模型请求也会产生费用。url 检查站点和路径，不能保证页面实际可达。没有自动目标的铺垫句只作观察。

review 用于人工判断。调侃场景以回应实际语气为通过，复读、混入酒梗、意图不清为部分，主要按饮料或闭嘴理解为失败。真在点单时按饮料判。释义题另看是否讲清原意。链接题区分正文、摘要、标题和受限提示。自动检查与复核同时保留。稳定通过要求同一输入至少有两次可评，且所有轮次都通过。执行错误、前文中断、未执行和未复核不参与稳定性排名。

manifest.json 是输入快照，round-*.log 为每轮证据，report 下含交互页、逐条结果和汇总 JSON。仅发送 QQ 原生表情时，报告在回答栏显示表情编号，原始日志保留空文本和 face 字段。只保留本地使用，日志可能包含外部网页或工具输出。
