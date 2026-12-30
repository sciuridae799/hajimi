package core

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestNoticeAndDeliveryReplay(t *testing.T) {
	cfg := Config{StatePath: filepath.Join(t.TempDir(), "s.json"), ChannelBackend: "qq_onebot", ManagedGroups: true, OwnerQQ: []int64{7}}
	m := &SessionManager{config: &cfg, state: sessionState{Groups: []int64{42}}}
	q := (&Chat{sessions: m}).QQ(t.Context())
	for _, body := range []string{"618 **甲**[[split]]乙", "另一条", "另一条"} {
		q.recordNotice(object{"notice_type": "gray_tip", "group_id": 42, "user_id": 8, "time": 1680, "raw_message": body})
	}
	q.recordNotice(object{"notice_type": "notify", "sub_type": "poke", "group_id": 42, "user_id": 8, "target_id": 9, "time": 1680, "action": "摇了摇", "suffix": "的尾巴"})
	snap, e := q.historyCache(t.Context(), "group-42", object{})
	if e != nil || len(snap.Rows) != 3 {
		t.Fatal(e, snap.Rows)
	}
	p := &part{QQEvent: QQEvent{Incoming: Incoming{Channel: "qq", UserID: 7}}}
	for _, r := range snap.Rows {
		if got := q.messagePreview(t.Context(), p, "42", r.ID); got.Reply != r.Text {
			t.Fatal(got.Reply, r.Text)
		}
	}
	out := q.directoryTask(t.Context(), p, "导出 42 --cache-only --query 618")
	if !out.Verbatim || !json.Valid([]byte(out.Reply)) || !strings.Contains(out.Reply, "**甲**[[split]]乙") {
		t.Fatal(out)
	}
	g := &groupLog{serial: 4}
	q.groups[42] = g
	for _, step := range []struct {
		serial uint64
		ok     int
		want   uint64
	}{{4, 0, 0}, {3, 1, 3}, {1, 1, 3}, {4, 1, 4}} {
		<-q.Submit(QQEvent{Incoming: Incoming{IsGroup: true, GroupID: 42, UserID: 7}, Notice: "delivery", DeliverySerial: step.serial, EventType: step.ok})
		if g.delivered != step.want {
			t.Fatal(g.delivered)
		}
	}
}
