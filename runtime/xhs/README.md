# 小红书公开笔记读取器

[上游的 QQ 提示](https://github.com/majmadoka/madoka/blob/99e1cb85a2d083b51f11b412263a58cc447f9aee/src/channel/qq/mod.rs#L7340-L7345)会引导具备工具能力的运行时使用 [xhsscope](https://github.com/majmadoka/madoka/blob/fe15421a39fb271cc8bb8415218f75507ad6a248/scripts/core/xhsscope#L219-L237)。该脚本依赖独立安装的 xhs 程序。原作者的私有安装细节没有随仓库发布。

这里提供兼容 info 子命令的独立 Python 适配器。它按 [XHS-Downloader 的页面请求流程](https://github.com/JoeanAmier/XHS-Downloader/blob/798efad312117471105b017c96b8010f3bc0ddc7/source/application/request.py)读取公开 HTML，保留 TLS 校验。使用 [原版 Converter](https://github.com/JoeanAmier/XHS-Downloader/blob/798efad312117471105b017c96b8010f3bc0ddc7/source/expansion/converter.py) 解析手机分享和桌面网页的公开状态。适配器核对笔记编号，提取标题、作者、desc 和媒体地址。脚本不读取浏览器 Cookie，不访问登录页，不执行页面脚本。图片和视频仍交给已有 Go 媒体处理逻辑。

## 安装

从 hajimi-go 目录，使用 Python 3.12 和 venv 执行 `bash runtime/xhs/install.sh`。可附加绝对路径指向本地 wheel 目录。依赖按上游锁定版本安装到 `data/runtime/xhs`，不会替换全局 xhs。复制到新目录后要重新执行安装脚本，避免虚拟环境引用旧路径。

## 数据范围

1. 只处理用户本条消息的公开网址，不从引用或群背景自动取链接。对接的 xhsscope 使用管道传递签名链接和结构化结果，避免链接参数出现在命令行和会话索引。
2. 普通分享会将正文与近期对话交给当前模型，允许安静。线上已启用 [features] xhs_images，公开配图也作为图片输入，普通分享每轮最多两篇，每篇最多六张。说「只看正文」可跳过读图。原文命令直接显示笔记，不调用模型。
3. 遇到登录、验证或没有匹配笔记的页面，只说明是否拿到了卡片，不回显摘要。图片里面的文字不属于 desc 正文。
4. 适配器读取的 JSON 输出最多 256 KiB。原脚本的普通文字输出仍遵守原有长度限制。

## 来源与许可

本目录的 Python 适配器和原版 converter.py 使用 [GPL-3.0](LICENSE)。converter.py 来自 JoeanAmier/XHS-Downloader 版本 798efad312117471105b017c96b8010f3bc0ddc7，未经改动。请求配置参照上游 source/module/static.py 和 source/module/manager.py。与 Go 核心通过命令行和标准输入输出交互。
