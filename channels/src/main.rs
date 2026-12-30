//! Kovi 是唯一的 QQ 连接。Go 子进程独占访问策略、调度、会话和模型。
mod qq;
mod reply;
mod style;

use kovi::{
    RuntimeBot,
    driver::{Driver, DriverEvent},
    futures_util::StreamExt,
};
use kovi_onebot::MsgEvent;
use serde::Deserialize;
use serde_json::Value;
use std::{
    collections::{HashMap, VecDeque},
    io,
    process::Stdio,
    sync::Arc,
    time::Duration,
};
use tokio::{
    io::{AsyncBufReadExt, AsyncWriteExt, BufReader},
    process::Command,
    sync::mpsc,
    time::timeout,
};

#[derive(Clone)]
struct Target {
    event: Arc<MsgEvent>,
    bot: Arc<RuntimeBot>,
}
type Events = mpsc::Sender<(Value, Option<Target>)>;
type Error = Box<dyn std::error::Error + Send + Sync>;

#[derive(Deserialize)]
#[serde(untagged)]
enum Response {
    Fetch {
        fetch: u64,
        #[serde(default)]
        voice: String,
    },
    Lookup {
        lookup: u64,
        token: u64,
        kind: String,
        reference: String,
    },
    Reply {
        id: u64,
        text: String,
        no_quote: bool,
        fold_at: usize,
        #[serde(default)]
        short: bool,
        #[serde(default)]
        quote: i32,
        #[serde(default)]
        mention: i64,
        native: String,
        #[serde(default)]
        images: Option<Vec<String>>,
        #[serde(default)]
        layout: String,
        #[serde(default)]
        inline: Option<Vec<qq::Inline>>,
        #[serde(default)]
        serial: u64,
        #[serde(default)]
        verbatim: bool,
        name: String,
    },
}

fn bound_account() -> Result<Option<i64>, Error> {
    let Some(path) = std::env::var_os("HAJIMI_BINDING") else {
        return Ok(None);
    };
    let [bot, _]: [i64; 2] = serde_json::from_slice(&std::fs::read(path)?)?;
    if bot <= 0 {
        return Err("绑定账号无效".into());
    }
    Ok(Some(bot))
}

async fn probe(listen: bool) -> Result<(), Error> {
    let driver = qq::driver()?;
    let call = kovi::bot::SendApi::new("get_login_info", serde_json::json!({}));
    let result = timeout(Duration::from_secs(8), driver.api_handler(call))
        .await
        .map_err(|_| "OneBot 连接超时")?
        .map_err(|_| "无法连接 OneBot，请检查正向 WebSocket 地址、服务状态和令牌")?
        .map_err(|_| "OneBot 拒绝 get_login_info，请检查登录状态")?;
    let uid = result.data["user_id"]
        .as_i64()
        .filter(|n| *n > 0)
        .ok_or("未取得已登录的 QQ 号")?;
    if bound_account()?.is_some_and(|bound| bound != uid) {
        return Err("登录 QQ 与绑定账号不一致，已停止。".into());
    }
    println!("OneBot 已连接，登录 QQ 尾号 {:04}", uid % 10000);
    if !listen {
        return Ok(());
    }
    println!("60 秒内用另一个 QQ 号私聊发送 /a status。本模式不回发、不调用模型。");
    timeout(Duration::from_secs(60), async {
        let mut stream = driver.event_channel().await?;
        while let Some(item) = stream.next().await {
            let DriverEvent::Normal(v) = item? else { break };
            if v["post_type"] == "message"
                && v["message_type"] == "private"
                && v["self_id"] == uid
                && v["user_id"] != uid
                && v["raw_message"]
                    .as_str()
                    .is_some_and(|t| t.trim() == "/a status")
            {
                println!("已收到测试私聊，QQ 入站正常。");
                return Ok::<(), Error>(());
            }
        }
        Err("OneBot 事件连接已关闭".into())
    })
    .await
    .map_err(|_| "未在限定时间内收到测试私聊")?
}

#[tokio::main]
async fn main() -> Result<(), Error> {
    let args: Vec<_> = std::env::args().skip(1).collect();
    let check = match args.as_slice() {
        [] => false,
        [arg] if arg == "--probe" || arg == "--listen" => return probe(arg == "--listen").await,
        [arg] if arg == "--check" => true,
        _ => return Err("用法: hajimi [--check | --probe | --listen]".into()),
    };
    let (events, mut rx) = mpsc::channel(128);
    let bot = qq::build(events.clone(), bound_account()?)?;
    let mut child = Command::new(std::env::current_exe()?.with_file_name("hajimi-core"))
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .kill_on_drop(true)
        .spawn()?;
    let mut input = child.stdin.take().unwrap();
    let mut output = BufReader::new(child.stdout.take().unwrap()).lines();
    input.write_all(b"hajimi-im/1\n").await?;
    let startup = output
        .next_line()
        .await?
        .ok_or("Go 核心未能启动，请检查配置")?;
    if serde_json::from_str::<Value>(&startup)?["ready"] != true {
        return Err("Go 核心握手失败".into());
    }
    if check {
        drop(input);
        child.wait().await?;
        println!("QQ 与模型本地配置检查通过，未联网。");
        return Ok(());
    }
    // 回复始终绑定原始事件。仅在 Go 授权并开始处理后，按编号获取该消息的附件。
    let bridge = async {
        let mut next_id = 0u64;
        let mut recent = VecDeque::new();
        let mut pending = HashMap::<u64, Target>::new();
        // 同一会话的整组气泡按核心回包顺序送出，其他会话和媒体查询不必等待。
        let mut deliveries = HashMap::<_, tokio::task::JoinHandle<()>>::new();
        loop {
            tokio::select! {
                event=rx.recv()=>{
                    let (mut msg,target)=event.ok_or(io::Error::other("消息渠道已关闭"))?;
                    if let Some(target)=target {
                        let e=&target.event;
                        let key=(e.self_id,e.group_id,e.user_id,e.message_id,e.time);
                        if recent.contains(&key){continue}
                        if recent.len()==512 {recent.pop_front();}
                        recent.push_back(key);
                        next_id+=1;
                        msg["ID"]=next_id.into();
                        pending.insert(next_id,target);
                    }
                    let mut line=serde_json::to_vec(&msg)?;
                    line.push(b'\n');
                    input.write_all(&line).await?;
                }
                line=output.next_line()=>{
                    let line=line?.ok_or(io::Error::other("Go 核心意外退出"))?;
                    match serde_json::from_str(&line)? {
                        Response::Lookup{lookup,token,kind,reference}=>{
                            if kind!="reply" && kind!="forward" {
                                let tx=events.clone();
                                tokio::spawn(async move{
                                    let data=qq::query(&kind,&reference).await;
                                    let _=tx.send((serde_json::json!({"Resolved":token,"Data":data}),None)).await;
                                });
                            } else if let Some(target)=pending.get(&lookup).cloned(){
                                let tx=events.clone();
                                tokio::spawn(async move {
                                    let data=match kind.as_str(){
                                        "reply"=>match reference.parse::<i32>(){
                                            Ok(id)=>qq::fetch(&target.bot,"get_msg",serde_json::json!({"message_id":id})).await,
                                            _=>Value::Null,
                                        },
                                        "forward"=>qq::fetch(&target.bot,"get_forward_msg",serde_json::json!({"id":reference})).await,
                                        _=>Value::Null,
                                    };
                                    let _=tx.send((serde_json::json!({"Resolved":token,"Data":data.as_object()}),None)).await;
                                });
                            }
                        }
                        Response::Fetch{fetch,voice}=>{
                            if let Some(target)=pending.get(&fetch).cloned(){
                                let tx=events.clone();
                                tokio::spawn(async move {
                                    let items=qq::media(&target,&voice).await;
                                    let _=tx.send((serde_json::json!({"Fetched":fetch,"Items":items}),None)).await;
                                });
                            }
                        }
                        Response::Reply{id,text,no_quote,fold_at,short,quote,mention,native,images,name,layout,inline,serial,verbatim}=>{
                            if let Some(target)=pending.remove(&id) {
                                if !reply::is_noreply_response(&text) || !native.is_empty() || images.is_some() || !layout.is_empty() {
                                    let tx=events.clone();
                                    let e=&target.event;
                                    let key=(e.self_id,e.is_group(),if e.is_group(){e.group_id.unwrap_or(0)}else{e.user_id});
                                    deliveries.retain(|_, job| !job.is_finished());
                                    let previous=deliveries.remove(&key);
                                    let job=tokio::spawn(async move {
                                        if let Some(previous)=previous { let _=previous.await; }
                                        let segments=qq::Layout{slots:inline.as_deref().unwrap_or_default(), images:images.as_deref().unwrap_or_default()};
                                        let sent=qq::publish(&target,&text,no_quote,fold_at,short,quote,mention,&native,&name,&segments,&layout,verbatim).await;
                                        if target.event.is_group() && (serial>0 || !text.is_empty()){
                                            let e=&target.event;
                                            let _=tx.send((serde_json::json!({"Notice":"delivery","DeliverySerial":serial,"MessageID":e.message_id,"UserID":e.user_id,"GroupID":e.group_id,"IsGroup":true,"EventType":if sent {1}else{0}}),None)).await;
                                        }
                                    });
                                    deliveries.insert(key,job);
                                }
                            }
                        }
                    }
                }
            }
        }
    };
    tokio::select! {
        result=bridge=>return result,
        exit=bot.run()=>if matches!(exit,kovi::ExitEvent::FromDrive){return Err("OneBot 连接已关闭，请检查服务端和 kovi.conf.toml".into())},
    }
    drop(input);
    child.wait().await?;
    Ok(())
}
