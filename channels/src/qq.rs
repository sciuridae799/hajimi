//! 从 上游 0e4a289 src/channel/qq/mod.rs 提取文本收发、引用和临时会话逻辑。
use crate::{Events, Target, reply::split_utf8_chunks};
use kovi::{Message, PluginBuilder as plugin, RuntimeBot};
use kovi_onebot::{
    EventRegistrar as _, MessageRegistrar as _, MsgEvent, NoticeEvent, OnebotTrait as _,
};
use serde_json::{Value, json};
use std::{sync::Arc, time::Duration};

pub static LIVE: std::sync::OnceLock<Arc<RuntimeBot>> = std::sync::OnceLock::new();
pub async fn query(kind: &str, raw: &str) -> Value {
    let Some(bot) = LIVE.get() else {
        return Value::Null;
    };
    let Ok(params) = serde_json::from_str::<Value>(raw) else {
        return Value::Null;
    };
    match kind {
        "get_image"
        | "get_file"
        | "get_record"
        | "fetch_ptt_text"
        | "get_group_list"
        | "get_friend_list"
        | "get_stranger_info"
        | "get_group_info"
        | "get_group_member_list"
        | "get_essence_msg_list"
        | "_get_group_notice"
        | "get_group_honor_info"
        | "get_group_msg_history"
        | "get_friend_msg_history"
        | "get_group_root_files"
        | "get_group_files_by_folder"
        | "get_group_file_url"
        | "get_group_system_msg"
        | "set_group_add_request"
        | "set_friend_add_request"
        | "set_input_status"
        | "get_msg"
        | "get_forward_msg"
        | "send_private_msg"
        | "send_group_msg"
        | "group_poke"
        | "set_msg_emoji_like" => {
            match tokio::time::timeout(Duration::from_secs(9), bot.send_api_return(kind, params))
                .await
            {
                Ok(Ok(r)) if r.retcode == 0 => json!({"ok":true,"result":r.data}),
                _ => Value::Null,
            }
        }
        _ => Value::Null,
    }
}
pub fn driver() -> Result<kovi_onebot::OneBotDriver, String> {
    // 先用驱动的类型校验，避免缺少字段时 Kovi 交互式重写用户配置。
    let raw = std::fs::read_to_string("kovi.conf.toml")
        .map_err(|e| format!("读取 kovi.conf.toml 失败: {e}"))?;
    let _: kovi::config::kovi_conf::KoviConf =
        toml::from_str(&raw).map_err(|_| "请检查 kovi.conf.toml 的 [config]")?;
    let cfg: kovi_onebot::OneBotDriverConfig =
        toml::from_str(&raw).map_err(|_| "请检查 kovi.conf.toml 的 [server]")?;
    Ok(kovi_onebot::OneBotDriver::new(cfg))
}

pub fn build(events: Events, bound: Option<i64>) -> Result<kovi::Bot, String> {
    let driver = driver()?;
    let kovi_config = kovi::load_local_conf().map_err(|e| e.to_string())?;
    kovi::logger::try_set_logger_use_env();
    let mut bot = kovi::Bot::build(kovi_config, driver);
    bot.mount_plugin(kovi::plugin::Plugin::new(
        env!("CARGO_PKG_NAME"),
        env!("CARGO_PKG_VERSION"),
        Arc::new(move || {
            let events = events.clone();
            Box::pin(async move {
                let bot = plugin::get_runtime_bot();
                let _=LIVE.set(bot.clone());
                let requests=events.clone();
                plugin::on_request(move |e:Arc<kovi_onebot::RequestEvent>| {
                    let tx=requests.clone();
                    async move{
                        if bound.is_some_and(|id|id!=e.self_id){return}
                        let v=&e.original_json;
                        let _=tx.send((json!({"Notice":"request","Request":v}),None)).await;
                    }
                });
                let tx=events.clone();
                plugin::on_notice(move |event:Arc<NoticeEvent>| {
                    let tx=tx.clone();
                    async move {
                        let data=&event.original_json;
                        if bound.is_some() && json_i64(data.get("self_id"))!=bound {return}
                        let kind=match event.notice_type.as_str(){
                            "group_recall" | "friend_recall"=>"recall",
                            "notify" if data["sub_type"]=="input_status"=>"typing",
                            "notify" | "gray_tip" => {
                                let _=tx.send((json!({"Notice":"gray_tip","Request":data}),None)).await;
                                return;
                            }
                            _=>return,
                        };
                        let group=json_i64(data.get("group_id")).unwrap_or(0);
                        let notice=json!({"Notice":kind,"UserID":json_i64(data.get("user_id")),
                            "GroupID":group,"IsGroup":group!=0,"MessageID":json_i64(data.get("message_id")),
                            "EventType":json_i64(data.get("event_type")).unwrap_or(1)});
                        let _=tx.send((notice,None)).await;
                    }
                });
                plugin::on_msg(move |event: Arc<MsgEvent>| {
                    let tx=events.clone();
                    let bot=Arc::clone(&bot);
                    async move {
                        if bound.is_some_and(|uid| event.self_id!=uid){return}
                        handle_message(tx,bot,event).await
                    }
                });
            })
        }),
    ));
    Ok(bot.set_plugin_startup_use_file())
}

async fn handle_message(events: Events, bot: Arc<RuntimeBot>, event: Arc<MsgEvent>) {
    if event.user_id == event.self_id {
        return;
    }
    let (text, is_at_bot, reply_msg_id, share) = parse_incoming_segments(&event);
    let has_media = event.message.iter().any(|s| {
        matches!(s.kind.as_str(), "image" | "record" | "file" | "video")
            || (s.kind == "mface" && mface_has_image(&s.data))
    });
    let refs: Vec<Value> = event
        .message
        .iter()
        .filter(|s| {
            matches!(s.kind.as_str(), "reply" | "forward" | "node")
                || (s.kind == "xml"
                    && s.data["data"].as_str().is_some_and(|v| {
                        v.contains("viewMultiMsg")
                            || v.contains("serviceID=\"35\"")
                            || v.contains("serviceID='35'")
                    }))
                || (s.kind == "json"
                    && s.data.to_string().to_ascii_lowercase().contains("multimsg"))
        })
        .map(|s| json!({"type":s.kind,"data":s.data}))
        .collect();
    if !is_at_bot && text.trim().is_empty() && !has_media && refs.is_empty() {
        return;
    }
    let is_group = event.is_group();
    let mut is_reply_to_bot = false;
    if let Some(id) = reply_msg_id.filter(|_| is_group && !is_at_bot) {
        let Ok(Ok(resp)) = tokio::time::timeout(Duration::from_secs(4), bot.get_msg(id)).await
        else {
            return;
        };
        let sender = json_i64(resp.data.pointer("/sender/user_id"))
            .or_else(|| json_i64(resp.data.get("user_id")));
        is_reply_to_bot = resp.retcode == 0 && sender == Some(event.self_id)
            && json_i64(resp.data.get("group_id")).is_none_or(|id| Some(id) == event.group_id)
            && json_i64(resp.data.get("message_id")).is_none_or(|mid| mid == i64::from(id));
    }
    let msg = json!({
        "Channel": "qq", "Timestamp": event.time, "SelfID": event.self_id, "UserID": event.user_id, "GroupID": if is_group {event.group_id.unwrap_or(0)} else {0},
        "Name":event.original_json["sender"]["card"].as_str().filter(|s|!s.is_empty()).or_else(||event.original_json["sender"]["nickname"].as_str()),"Card":share,"MessageID":event.message_id,"MediaKind":event.message.iter().find_map(|s|match s.kind.as_str(){
            "mface" if mface_has_image(&s.data) => Some("sticker"),
            "image" if json_i64(s.data.get("sub_type")).unwrap_or(0)>0 => Some("sticker"),
            "image"|"record"|"file"|"video"=>Some(s.kind.as_str()),_=>None}),
        "HasMedia":has_media,"Refs":refs,
        "FriendPrivate": !is_group && event.sub_type=="friend" && temp_session_group_id(&event).is_none(), "IsGroup": is_group, "AtBot": is_at_bot, "ReplyToBot": is_reply_to_bot, "Text": text
    });
    let _ = events.send((msg, Some(Target { event, bot }))).await;
}

pub(crate) fn format_face_segment(data: &Value) -> String {
    let raw_text = data
        .get("text")
        .and_then(|v| v.as_str())
        .or_else(|| data.get("summary").and_then(|v| v.as_str()))
        .or_else(|| {
            data.get("raw")
                .and_then(|r| r.get("faceText"))
                .and_then(|v| v.as_str())
        })
        .map(|s| s.trim().trim_start_matches('/').trim())
        .filter(|s| !s.is_empty());
    let is_super = data.get("resultId").is_some();
    let label = if is_super { "大表情" } else { "表情" };
    if let Some(desc) = raw_text {
        return format!("[{label}:{desc}]");
    }
    let fid = data.get("id").and_then(|v| {
        v.as_str()
            .map(str::trim)
            .filter(|s| !s.is_empty())
            .map(str::to_string)
            .or_else(|| v.as_i64().map(|n| n.to_string()))
    });
    if let Some(id) = fid {
        format!("[{label}:{id}]")
    } else {
        format!("[{label}]")
    }
}

pub(crate) fn format_mface_segment(data: &Value) -> String {
    let desc = data
        .get("summary")
        .and_then(|v| v.as_str())
        .or_else(|| data.get("text").and_then(|v| v.as_str()))
        .map(str::trim)
        .filter(|s| !s.is_empty());
    if let Some(s) = desc {
        format!("[表情:{s}]")
    } else {
        "[大表情]".to_string()
    }
}

fn parse_incoming_segments(event: &MsgEvent) -> (String, bool, Option<i32>, Value) {
    let mut share = Value::Null;
    let self_id_str = event.self_id.to_string();
    let mut is_at_bot = false;
    let mut reply_msg_id = None;
    let mut text = String::new();
    for seg in event.message.iter() {
        if seg.kind == "reply" {
            if reply_msg_id.is_none() {
                reply_msg_id = seg.data.get("id").and_then(|v| {
                    v.as_i64()
                        .and_then(|n| i32::try_from(n).ok())
                        .or_else(|| v.as_str().and_then(|s| s.trim().parse::<i32>().ok()))
                });
            }
        } else if seg.kind == "at" {
            let qq = seg.data.get("qq").and_then(|v| {
                v.as_str()
                    .map(|s| s.to_string())
                    .or_else(|| v.as_i64().map(|n| n.to_string()))
            });
            if qq.as_deref() == Some(self_id_str.as_str()) {
                is_at_bot = true;
            } else if let Some(other_qq) = qq {
                text.push_str(&format!("[at:{other_qq}] "));
            }
        } else if seg.kind == "json" {
            let raw = &seg.data["data"];
            let card = raw
                .as_str()
                .and_then(|v| serde_json::from_str::<Value>(v).ok())
                .unwrap_or_else(|| raw.clone());
            for path in [
                "/meta/detail_1/qqdocurl",
                "/meta/news/jumpUrl",
                "/meta/detail_1/jumpUrl",
                "/meta/news/url",
            ] {
                if let Some(link) = card
                    .pointer(path)
                    .and_then(Value::as_str)
                    .filter(|v| v.starts_with("https://") || v.starts_with("http://"))
                {
                    let meta = card
                        .pointer(path.rsplit_once('/').unwrap().0)
                        .unwrap_or(&Value::Null);
                    if share.is_null() {
                        share = json!({"URL":link,"Title":meta["title"].as_str(),"Description":meta["desc"].as_str()});
                    }
                    text.push(' ');
                    text.push_str(link);
                    // QQ 可以把提问紧贴在 JSON 卡片的下一段，不能拼进签名链接。
                    text.push(' ');
                    break;
                }
            }
        } else if seg.kind == "text" {
            if let Some(t) = seg.data.get("text").and_then(|v| v.as_str()) {
                text.push_str(t);
            }
        } else if seg.kind == "face" {
            text.push_str(&format_face_segment(&seg.data));
        } else if seg.kind == "mface" {
            text.push_str(&format_mface_segment(&seg.data));
        }
    }
    if text.is_empty() {
        if let Some(raw) = event.borrow_text() {
            text = raw.to_string();
        }
    }
    if text.as_bytes().contains(&0) {
        text = text.replace('\0', "");
    }

    (text, is_at_bot, reply_msg_id, share)
}

fn json_i64(val: Option<&Value>) -> Option<i64> {
    val.and_then(|v| {
        v.as_i64()
            .or_else(|| v.as_str().and_then(|s| s.trim().parse::<i64>().ok()))
    })
}

fn prepend_reply_segment(msg: Message, quote_msg_id: i32) -> Message {
    let mut out = Message::new();
    out.push_reply(quote_msg_id);
    for seg in msg.into_iter() {
        out.push(seg);
    }
    out
}

fn extract_temp_session_group_id(
    sub_type: &str,
    group_id: Option<i64>,
    original_json: &Value,
) -> Option<i64> {
    if sub_type != "group" {
        return None;
    }
    group_id
        .filter(|&gid| gid > 0)
        .or_else(|| {
            json_i64(original_json.get("sender").and_then(|s| s.get("group_id")))
                .filter(|&gid| gid > 0)
        })
        .or_else(|| json_i64(original_json.get("group_id")).filter(|&gid| gid > 0))
        .or_else(|| json_i64(original_json.get("temp_source")).filter(|&gid| gid > 0))
}

fn temp_session_group_id(event: &MsgEvent) -> Option<i64> {
    if event.is_group() {
        return None;
    }
    extract_temp_session_group_id(&event.sub_type, event.group_id, &event.original_json)
}

fn message_to_onebot_segments(msg: &Message) -> Vec<Value> {
    msg.iter()
        .map(|seg| {
            serde_json::json!({
                "type": seg.kind,
                "data": seg.data,
            })
        })
        .collect()
}

fn dispatch_event_reply(event: &MsgEvent, msg: Message) {
    if let Some(temp_gid) = temp_session_group_id(event) {
        let segments = message_to_onebot_segments(&msg);
        let send_msg = kovi::bot::SendApi::new(
            "send_private_msg",
            serde_json::json!({
                "user_id": event.user_id,
                "group_id": temp_gid,
                "message": segments,
                "auto_escape": false,
            }),
        );
        kovi::bot::runtimebot::send_api_request_with_forget(&event.api_tx, send_msg);
    } else {
        event.reply(msg);
    }
}

// 只允许对原始事件里的媒体段调用固定的 OneBot API。对方发来的文字不作为路径。
pub(crate) async fn fetch(bot: &RuntimeBot, action: &str, args: Value) -> Value {
    match tokio::time::timeout(Duration::from_secs(6), bot.send_api_return(action, args)).await {
        Ok(Ok(res)) if res.retcode == 0 => res.data,
        _ => Value::Null,
    }
}

fn mface_has_image(data: &Value) -> bool {
    data["url"]
        .as_str()
        .is_some_and(|s| s.starts_with("https://"))
        || data["base64"].as_str().is_some_and(|s| !s.is_empty())
        || data["file"]
            .as_str()
            .is_some_and(|s| s.starts_with("base64://"))
}

pub async fn media(target: &Target, voice: &str) -> Vec<Value> {
    let mut items = Vec::new();
    let mut size = 0;
    for seg in target.event.message.iter() {
        let kind = match seg.kind.as_str() {
            "mface" if mface_has_image(&seg.data) => "image",
            kind => kind,
        };
        let action = match kind {
            "image" => "get_image",
            "file" | "video" => "get_file",
            "record" => "get_record",
            _ => continue,
        };
        if items.len() >= 8 {
            items.push(json!({"Kind":"overflow"}));
            break;
        }
        let data = &seg.data;
        let field = |key: &str| data.get(key).and_then(Value::as_str).unwrap_or("");
        let mut transcript = String::new();
        if kind == "record" && voice != "audio" {
            transcript = ["transcript", "asr_text"]
                .iter()
                .map(|key| field(key).trim())
                .find(|s| !s.is_empty())
                .unwrap_or_default()
                .to_owned();
        }
        let mut url = field("url").to_owned();
        let mut encoded = field("base64").to_owned();
        if let Some(raw) = field("file").strip_prefix("base64://") {
            encoded = raw.to_string()
        }
        // 语音条可能只有原始 QQ 编码的 URL。转码与官方转写并行，互不阻塞。
        let text_request = async {
            if kind == "record" && voice != "audio" && transcript.is_empty() {
                fetch(
                    &target.bot,
                    "fetch_ptt_text",
                    json!({"message_id":target.event.message_id}),
                )
                .await
            } else {
                Value::Null
            }
        };
        let media_request = async {
            if !encoded.is_empty() || (kind == "record" && voice=="transcript") || (kind != "record" && url.starts_with("https://")) {
                return Value::Null;
            }
            let args = if kind == "record" {
                if !field("file").is_empty() {
                    json!({"file":field("file"),"out_format":"mp3"})
                } else {
                    json!({"file_id":data.get("file_id"),"out_format":"mp3"})
                }
            } else {
                let file = data
                    .get("file_id")
                    .or_else(|| data.get("file"))
                    .or_else(|| data.get("id"));
                json!({"file":file})
            };
            fetch(&target.bot, action, args).await
        };
        let (text, media) = tokio::join!(text_request, media_request);
        if let Some(value) = text["text"].as_str() {
            transcript = value.trim().to_owned();
        }
        if let Some(value) = media["base64"].as_str() {
            encoded = value.to_owned();
        }
        if let Some(remote) = media["url"].as_str().filter(|s| s.starts_with("https://")) {
            url = remote.to_owned();
        }
        if kind == "record" && voice=="transcript" {
            encoded.clear();
            url.clear();
        }
        size += encoded.len() + transcript.len();
        // 允许一段 50 MiB 的内联视频，按类大小及总预算由 Go 复核。
        if size > 88 * 1024 * 1024 {
            return vec![];
        }
        let mut name = field("name");
        if name.is_empty() && kind == "file" && !field("file").starts_with("base64://") {
            name = field("file")
        }
        items.push(
            json!({"Kind":kind,"Name":name,"Base64":encoded,"URL":url,"Transcript":transcript}),
        );
    }
    items
}

// 接收 Go 已经批准的动作。操作目标始终取自原消息，不能通过模型指定其他账号或群。
async fn send_segments(target: &Target, msg: Message) -> bool {
    let e = &target.event;
    let mut params = json!({"message":message_to_onebot_segments(&msg),"auto_escape":false});
    let action = if e.is_group() {
        params["group_id"] = json!(e.group_id);
        "send_group_msg"
    } else {
        params["user_id"] = json!(e.user_id);
        if let Some(group) = temp_session_group_id(e) {
            params["group_id"] = json!(group);
        }
        "send_private_msg"
    };
    matches!(tokio::time::timeout(Duration::from_secs(8),target.bot.send_api_return(action,params)).await,Ok(Ok(r)) if r.retcode==0)
}

// 与原版 MsgPart 一样按气泡内的顺序构造 OneBot 段。标记由 Go 权限检查后生成。
#[derive(serde::Deserialize)]
#[serde(rename_all = "PascalCase")]
pub(crate) struct Inline {
    at: i64,
    image: usize,
}

#[derive(Default)]
pub(crate) struct Layout<'a> {
    pub slots: &'a [Inline],
    pub images: &'a [String],
}

impl Layout<'_> {
    // 只解释 Go 本轮批准的槽位。正文中的 CQ 码、网址或本地路径始终是文字。
    fn append(&self, msg: &mut Message, text: &str, group: bool) {
        let mut start = 0;
        if !self.slots.is_empty() {
            for (pos, ch) in text.char_indices() {
                let Some(idx) = (ch as usize).checked_sub(0xe000) else {
                    continue;
                };
                let Some(slot) = self.slots.get(idx) else {
                    continue;
                };
                if start < pos {
                    msg.push_text(&text[start..pos]);
                }
                if group && slot.at > 0 {
                    msg.push(kovi::Segment {
                        kind: "at".into(),
                        data: json!({"qq":slot.at.to_string()}),
                    });
                } else if let Some(file) = slot
                    .image
                    .checked_sub(1)
                    .and_then(|i| self.images.get(i))
                    .filter(|s| s.starts_with("base64://"))
                {
                    msg.push_image(file.as_str());
                }
                start = pos + ch.len_utf8();
            }
        }
        if start < text.len() {
            msg.push_text(&text[start..]);
        }
    }
}

// 群长回复按 上游 99e1cb8 的实际消息段计数和合并转发。
const GROUP_FORWARD_SEND_TIMEOUT: Duration = Duration::from_secs(12);

fn bot_login_identity_cache() -> &'static std::sync::Mutex<Option<(i64, String)>> {
    static CACHE: std::sync::OnceLock<std::sync::Mutex<Option<(i64, String)>>> =
        std::sync::OnceLock::new();
    CACHE.get_or_init(|| std::sync::Mutex::new(None))
}

fn forward_display_name(configured: &str, nickname: &str) -> String {
    [configured, nickname, "哈基米"]
        .into_iter()
        .map(str::trim)
        .find(|s| !s.is_empty())
        .unwrap()
        .to_owned()
}

async fn resolve_bot_forward_identity(
    bot: &RuntimeBot,
    fallback_self_id: i64,
    name: &str,
) -> (i64, String) {
    if fallback_self_id > 0 && !name.trim().is_empty() {
        return (fallback_self_id, name.trim().to_owned());
    }
    if let Some((uid, nickname)) = bot_login_identity_cache()
        .lock()
        .unwrap_or_else(|e| e.into_inner())
        .clone()
    {
        if uid > 0 && (fallback_self_id <= 0 || uid == fallback_self_id) {
            return (uid, forward_display_name(name, &nickname));
        }
    }
    if let Ok(Ok(resp)) = tokio::time::timeout(Duration::from_secs(3), bot.get_login_info()).await {
        if resp.retcode == 0 {
            let uid = json_i64(resp.data.get("user_id"))
                .filter(|&v| v > 0)
                .unwrap_or(fallback_self_id);
            let nickname = resp
                .data
                .get("nickname")
                .and_then(|v| v.as_str())
                .map(str::trim)
                .unwrap_or_default();
            if uid > 0 {
                *bot_login_identity_cache()
                    .lock()
                    .unwrap_or_else(|e| e.into_inner()) = Some((uid, nickname.to_owned()));
                return (uid, forward_display_name(name, nickname));
            }
        }
    }
    (fallback_self_id.max(0), forward_display_name(name, ""))
}

fn is_message_empty(msg: &Message) -> bool {
    msg.iter().next().is_none()
}

fn visible_text_chars(messages: &[&Message]) -> usize {
    messages
        .iter()
        .flat_map(|m| m.iter())
        .filter(|seg| seg.kind == "text")
        .filter_map(|seg| seg.data.get("text").and_then(|v| v.as_str()))
        .map(|t| t.chars().count())
        .sum()
}

fn should_fold_group_reply(messages: &[&Message], threshold: Option<usize>) -> bool {
    let Some(limit) = threshold.filter(|&n| n > 0) else {
        return false;
    };
    if messages.is_empty() {
        return false;
    }
    visible_text_chars(messages) >= limit
}

fn build_group_forward_payload(
    group_id: i64,
    self_id: i64,
    nickname: &str,
    messages: &[&Message],
) -> Value {
    let uin = self_id.to_string();
    let display_name = {
        let trimmed = nickname.trim();
        if trimmed.is_empty() {
            "哈基米"
        } else {
            trimmed
        }
    };
    let nodes: Vec<Value> = messages
        .iter()
        .filter(|m| !is_message_empty(m))
        .map(|m| {
            serde_json::json!({
                "type": "node",
                "data": {
                    "user_id": uin,
                    "uin": uin,
                    "nickname": display_name,
                    "name": display_name,
                    "content": message_to_onebot_segments(m),
                }
            })
        })
        .collect();
    serde_json::json!({
        "group_id": group_id,
        "messages": nodes,
    })
}

async fn try_send_group_forward_reply(
    bot: &RuntimeBot,
    group_id: i64,
    fallback_self_id: i64,
    name: &str,
    messages: &[&Message],
    threshold: usize,
    text_chars: usize,
) -> bool {
    let (self_id, nickname) = resolve_bot_forward_identity(bot, fallback_self_id, name).await;
    let payload = build_group_forward_payload(group_id, self_id, &nickname, messages);
    let node_count = payload
        .get("messages")
        .and_then(|v| v.as_array())
        .map_or(0, Vec::len);
    if node_count == 0 {
        return false;
    }
    match tokio::time::timeout(
        GROUP_FORWARD_SEND_TIMEOUT,
        bot.send_api_return("send_group_forward_msg", payload),
    )
    .await
    {
        Ok(Ok(resp)) if resp.retcode == 0 => {
            eprintln!(
                "[forward-reply] ok (group={group_id} nodes={node_count} text_chars={text_chars} threshold={threshold})"
            );
            true
        }
        Ok(Ok(resp)) => {
            eprintln!(
                "[forward-reply] api failed (group={group_id} nodes={node_count}): retcode={} status={}; falling back to normal bubbles",
                resp.retcode, resp.status
            );
            false
        }
        Ok(Err(err)) => {
            eprintln!(
                "[forward-reply] send error (group={group_id} nodes={node_count}): {err:?}; falling back to normal bubbles"
            );
            false
        }
        Err(_) => {
            eprintln!(
                "[forward-reply] timed out (group={group_id} nodes={node_count}); falling back to normal bubbles"
            );
            false
        }
    }
}

pub(crate) async fn publish(
    target: &Target,
    text: &str,
    no_quote: bool,
    fold_at: usize,
    short: bool,
    quote: i32,
    mention: i64,
    native: &str,
    name: &str,
    segments: &Layout<'_>,
    layout: &str,
    verbatim: bool,
) -> bool {
    let e = &target.event;
    if verbatim {
        let mut msg = Message::new();
        msg.push_text(text);
        return send_segments(target, msg).await;
    }
    if !native.is_empty() && native != "poke" {
        let mut msg = Message::new();
        if let Some(id) = native
            .strip_prefix("face:")
            .and_then(|s| s.parse::<i64>().ok())
        {
            msg.push_face(id);
        } else if native.starts_with("base64://") {
            msg.push(kovi::Segment {
                kind: "image".to_string(),
                data: json!({"file":native,"sub_type":1,"summary":"[动画表情]"}),
            });
        } else {
            return false;
        }
        return send_segments(target, msg).await;
    }
    let images = &segments.images[..segments.images.len().min(6)];
    let clean = crate::style::clean(if layout.is_empty() { text } else { layout });
    let bubbles = crate::reply::split_bubbles_capped(&clean, if short { 16 } else { 6 });
    let mut prepared = Vec::with_capacity(bubbles.len());
    let mention = if e.is_group() { mention } else { 0 };
    for (i, bubble) in bubbles.into_iter().enumerate() {
        let mut msgs = Vec::new();
        for (j, chunk) in split_utf8_chunks(&bubble, 3500).into_iter().enumerate() {
            let msg = if layout.is_empty() {
                let mut msg = Message::new();
                if i == 0 && j == 0 && mention > 0 {
                    msg.push_at(&mention.to_string());
                }
                msg.push_text(chunk);
                msg
            } else {
                let mut msg = Message::new();
                segments.append(&mut msg, &chunk, e.is_group());
                msg
            };
            if !is_message_empty(&msg) {
                msgs.push(msg);
            }
        }
        prepared.push((bubble, msgs));
    }
    if layout.is_empty() && !images.is_empty() {
        let mut msg = Message::new();
        for uri in images.iter().filter(|u| u.starts_with("base64://")) {
            msg.push_image(uri.as_str());
        }
        if !is_message_empty(&msg) {
            prepared.push((String::new(), vec![msg]));
        }
    }

    let mut sent = false;
    if let Some(gid) = e.group_id.filter(|_| e.is_group() && fold_at > 0) {
        let messages: Vec<_> = prepared.iter().flat_map(|(_, msgs)| msgs).collect();
        if should_fold_group_reply(&messages, Some(fold_at)) {
            sent = try_send_group_forward_reply(
                &target.bot,
                gid,
                e.self_id,
                name,
                &messages,
                fold_at,
                visible_text_chars(&messages),
            )
            .await;
        }
    }
    if !sent {
        for (i, (bubble, msgs)) in prepared.into_iter().enumerate() {
            if i > 0 && !bubble.is_empty() {
                tokio::time::sleep(Duration::from_millis(
                    crate::style::bubble_pause_ms_with_mode(&bubble, short),
                ))
                .await;
            }
            for mut msg in msgs {
                if !sent && e.is_group() && !no_quote && !bubble.is_empty() {
                    msg = prepend_reply_segment(msg, if quote == 0 { e.message_id } else { quote });
                }
                if !e.is_group() && layout.is_empty() && !bubble.is_empty() {
                    dispatch_event_reply(e, msg);
                } else if !send_segments(target, msg).await {
                    return false;
                }
                sent = true;
            }
        }
    }
    if native == "poke" {
        let (action, params) = match e.group_id.filter(|_| e.is_group()) {
            Some(gid) => ("group_poke", json!({"group_id":gid,"user_id":e.user_id})),
            None => ("friend_poke", json!({"user_id":e.user_id})),
        };
        if !matches!(tokio::time::timeout(Duration::from_secs(5),target.bot.send_api_return(action,params)).await,Ok(Ok(r)) if r.retcode==0)
        {
            let mut msg = Message::new();
            msg.push_text("这次没有收到戳一戳的成功确认。");
            send_segments(target, msg).await;
        }
    }
    sent
}

#[cfg(test)]
mod layout_tests {
    use super::*;

    #[test]
    fn forward_name_follows_configuration_before_login_nickname() {
        assert_eq!(forward_display_name(" 哈基米 ", "旧昵称"), "哈基米");
        assert_eq!(forward_display_name(" ", " QQ昵称 "), "QQ昵称");
        assert_eq!(forward_display_name("", ""), "哈基米");
    }

    #[test]
    fn ordered_inline_actions() {
        let slots: Vec<Inline> = serde_json::from_value(json!([
            {"At":7,"Image":0},{"At":0,"Image":1},{"At":9,"Image":0}
        ]))
        .unwrap();
        let images = vec!["base64://YWJj".to_owned()];
        let layout = Layout {
            slots: &slots,
            images: &images,
        };
        let mut msg = Message::new();
        layout.append(
            &mut msg,
            &crate::style::clean("先\u{e000}看\u{e001}再\u{e002}"),
            true,
        );
        let parts = message_to_onebot_segments(&msg);
        let kinds: Vec<_> = parts.iter().map(|v| v["type"].as_str().unwrap()).collect();
        assert_eq!(kinds, ["text", "at", "text", "image", "text", "at"]);
        assert_eq!(parts[1]["data"]["qq"], "7");
        assert_eq!(parts[3]["data"]["file"], images[0]);
        assert_eq!(parts[5]["data"]["qq"], "9");
    }
}

#[cfg(test)]
mod ordered_reply_test {
    use super::*;
    #[test]
    fn keeps_authorized_segments_in_place() {
        let pics = ["base64://AA==".to_owned(), "base64://AQ==".to_owned()];
        let slots = [
            Inline { at: 0, image: 1 },
            Inline { at: 42, image: 0 },
            Inline { at: 0, image: 2 },
        ];
        let mut msg = Message::new();
        Layout {
            slots: &slots,
            images: &pics,
        }
        .append(
            &mut msg,
            &crate::style::clean("甲\u{e000}乙\u{e001}丙\u{e002}"),
            true,
        );
        let items = message_to_onebot_segments(&msg);
        assert_eq!(
            items
                .iter()
                .map(|i| i["type"].as_str().unwrap())
                .collect::<Vec<_>>(),
            ["text", "image", "text", "at", "text", "image"]
        );
        assert_eq!(items[5]["data"]["file"], pics[1]);
    }
}
