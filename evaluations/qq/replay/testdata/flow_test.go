package core

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func testSearchBot(t *testing.T) (*QQ, *modelClient) {
	dir := t.TempDir()
	base, _ := os.Getwd()
	cfg := Config{
		MemoryDir: filepath.Join(dir, "memory"), path: filepath.Join(base, "offline-test-no-config.toml"), ChannelBackend: "qq_onebot", ModelBackend: "deepseek_api",
		DeepSeek:  ModelConfig{APIBase: "https://api.deepseek.com/v1", Model: "deepseek-flash", TimeoutSecs: 60, MaxHistoryMessages: 60, Stream: true},
		StatePath: filepath.Join(dir, "sessions.json"), BotName: "哈基米", SoulPath: filepath.Join(base, "data/SOUL.md"), OwnerQQ: []int64{7},
		Tools:    ToolConfig{Enabled: true, OwnerOnly: true, MaxRounds: 3, Root: filepath.Join(dir, "tools")},
		Features: FeatureConfig{ExternalImages: true, ImageSearchAll: true}, ManagedGroups: true,
		ManagedDefaults:          ManagedGroupDefaults{MemberRead: true, Banter: true, DualAudio: true},
		GroupContextDefaultLimit: 30, GroupContextMaxChars: 8000, Interactions: InteractionConfig{Mentions: true, Poke: true, Stickers: true}}
	chat, err := cfg.OpenChat()
	if err != nil {
		t.Fatal(err)
	}
	chat.sessions.state.Groups = []int64{42}
	for _, name := range []string{"daily-topics.json", "daily-news.json"} {
		if b, err := os.ReadFile(filepath.Join(os.Getenv("RUN_ROOT"), name)); err == nil {
			os.WriteFile(filepath.Join(dir, name), b, 0600)
		}
	}
	return chat.QQ(t.Context()), chat.model
}

// 仅模拟测试群 42，43 的昵称用于验证跨群隔离。
func mockLookup(ctx context.Context, k, ref string) object {
	var arg object
	if json.Unmarshal([]byte(ref), &arg) != nil || field(arg, "group_id") != "42" {
		return nil
	}
	now := time.Now().In(qqZone)
	var result any
	switch k {
	case "get_group_info":
		result = object{"group_id": 42, "group_name": "榆树观星社", "member_count": 4, "max_member_count": 200}
	case "get_group_member_list":
		result = []any{object{"group_id": 42, "user_id": 7, "nickname": "北斗", "role": "owner"}, object{"group_id": 42, "user_id": 8, "nickname": "红枣", "card": "小熊饼干", "level": "16", "last_sent_time": now.Unix() - 55, "join_time": 1704067200}, object{"group_id": 42, "user_id": 99, "nickname": "哈基米"}, object{"group_id": 42, "user_id": 11, "nickname": "柚子", "card": "柚子老师", "level": "23", "last_sent_time": now.Unix() - 600, "join_time": 1704067200}, object{"group_id": 43, "user_id": 12, "nickname": "隔壁橘灯"}}
	case "get_essence_msg_list":
		result = []any{object{"group_id": 42, "message_id": 3001, "sender_id": 11, "content": "观星攻略：从南门出发，带红光手电和折叠椅。"}}
	case "_get_group_notice":
		result = []any{object{"publish_time": now.Unix() - 900, "pinned": 1, "message": object{"text": "观星报名周四中午截止，集合地是风铃广场。"}}, object{"publish_time": now.Unix() - 86000, "message": object{"text": "读书会暂定周六，主题是红楼梦。"}}}
	case "get_group_honor_info":
		result = object{"group_id": 42, "current_talkative": object{"nickname": "柚子老师", "day_count": 4}}
	case "get_group_root_files":
		result = object{"files": []any{object{"file_id": "a", "file_name": "夜观排班.txt", "file_size": 48}, object{"file_id": "b", "file_name": "交通预算.xlsx", "file_size": 1024}}}
	case "get_group_file_url":
		if field(arg, "file_id") != "a" {
			return nil
		}
		result = object{"base64": "5ZGo5LqU5YC854+t5piv55m95p6c77yM5aSH55So55S15rGg5pS+5Zyo6JOd6Imy5p+c5a2Q44CC"}
	case "get_group_msg_history":
		var msgs []any
		for i, x := range []struct {
			day      int
			uid      int
			who, txt string
		}{{2, 11, "柚子老师", "露营桌先放仓库"}, {1, 7, "北斗", "昨天定了带栗子糕"}, {1, 8, "小熊饼干", "交通报销上限是八十元"}, {1, 11, "柚子老师", "班车改成从松林站发车"}, {0, 8, "小熊饼干", "双筒望远镜我来带"}, {0, 11, "柚子老师", "晚餐吃青椒面"}, {0, 11, "柚子老师", "青椒面少放盐"}} {
			msgs = append(msgs, object{"group_id": 42, "message_id": 3001 + i, "user_id": x.uid, "time": now.AddDate(0, 0, -x.day).Unix() - int64(100-i), "sender": object{"user_id": x.uid, "nickname": x.who}, "raw_message": x.txt, "message": []any{object{"type": "text", "data": object{"text": x.txt}}}})
		}
		result = object{"messages": msgs}
	default:
		return nil
	}
	return object{"ok": true, "result": result}
}

var replayHTTP = regexp.MustCompile("HTTP [0-9]{3}")

func TestFeedsFlow(t *testing.T) {
	if os.Getenv("MON3TR_SYNTHETIC_EVAL") != "1" {
		t.Skip("live evaluation only")
	}
	var cases [][]string
	data, err := os.ReadFile(os.Getenv("SCENARIOS"))
	if err != nil || json.Unmarshal(data, &cases) != nil {
		t.Fatal("cases")
	}
	for i, cs := range cases {
		t.Run(fmt.Sprintf("case%02d", i+1), func(t *testing.T) {
			t.Parallel()
			q, m := testSearchBot(t)

			for j, txt := range cs {
				u, g := int64(txt[0]-'0'), int64(42)
				if u == 9 {
					u, g = 7, 0
				}
				txt = txt[1:]
				id := int64((i+1)*10 + j)
				start := time.Now()
				r := <-q.Submit(QQEvent{Incoming: Incoming{UserID: u, GroupID: g, IsGroup: g > 0, AtBot: g > 0, Channel: "qq", Text: txt, FriendPrivate: g == 0}, MessageID: id, SelfID: 99, Lookup: mockLookup})
				failure := ""
				if r.Err != nil {
					failure = replayHTTP.FindString(r.Err.Error())
					if failure == "" {
						failure = fmt.Sprintf("%T", r.Err)
					}
				}
				result := object{"model": m.config.Model, "failure": failure, "img": len(r.Images), "ms": time.Since(start).Milliseconds(), "ans": r.Reply, "err": r.Err != nil}
				if strings.HasPrefix(r.Native, "face:") {
					result["face"] = r.Native
				}
				b, _ := json.Marshal(result)
				fmt.Printf("RESULT %d %s\n", id, b)
				if r.Err != nil {
					t.Fail()
				}
			}
		})
	}
}
