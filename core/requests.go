package core

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type JoinRule struct {
	Name                                          string
	NotifyOwners                                  bool `toml:"notify_owners"`
	snapshot                                      bool
	Users                                         []int64  `toml:"users"`
	Enabled                                       *bool    `toml:"enabled"`
	Groups                                        []int64  `toml:"groups"`
	GroupKeywords                                 []string `toml:"group_name_keywords"`
	Target                                        string   `toml:"match_target"`
	Sensitive                                     bool     `toml:"case_sensitive"`
	All                                           []string `toml:"contains_all"`
	Any                                           []string `toml:"contains_any"`
	None                                          []string `toml:"not_contains"`
	Equals                                        *string  `toml:"equals"`
	Action                                        string   `toml:"action"`
	DelaySecs                                     int      `toml:"delay_secs"`
	Group                                         int64
	GroupName, Contains, Except, Decision, Reason string
	Delay                                         int
}

func matchGroupName(name string, words []string) bool {
	name = strings.ToLower(strings.TrimSpace(name))
	matched := false
	for _, word := range words {
		word = strings.TrimSpace(word)
		if word == "" {
			continue
		}
		if !strings.Contains(name, strings.ToLower(word)) {
			return false
		}
		matched = true
	}
	return matched
}

func snapshotRules(rules []JoinRule) []JoinRule {
	for i := range rules {
		rules[i].snapshot = true
		if rules[i].Target == "" {
			rules[i].Target = "answer"
		}
	}
	return rules
}

func (cfg *Config) joinRules(id int64) []JoinRule {
	v, ok := cfg.peer("group", id)
	if !ok || v.stale {
		return nil
	}
	return slices.Concat(v.Rules, cfg.JoinRules)
}

func (rule JoinRule) candidate(id int64) bool {
	if rule.Enabled != nil && !*rule.Enabled || rule.Group != 0 && rule.Group != id {
		return false
	}
	if slices.Contains(rule.Groups, id) || slices.ContainsFunc(rule.GroupKeywords, func(v string) bool { return strings.TrimSpace(v) != "" }) {
		return true
	}
	return len(rule.Groups) == 0 && (rule.Group == id || rule.GroupName != "" || rule.snapshot && len(rule.GroupKeywords) == 0)
}

// 保留旧版 contains/except 的大小写语义，新增规则可按答案匹配。
func (rule JoinRule) matches(comment string) bool {
	if rule.Contains != "" && !strings.Contains(comment, rule.Contains) || rule.Except != "" && strings.Contains(comment, rule.Except) {
		return false
	}
	switch rule.Target {
	case "答案", "answer":
		rows := strings.Split(strings.ReplaceAll(comment, "\r\n", "\n"), "\n")
		for i, row := range rows {
			line := strings.TrimSpace(row)
			if strings.HasPrefix(line, "答案：") || strings.HasPrefix(line, "答案:") {
				rows[i] = strings.TrimPrefix(strings.TrimPrefix(line, "答案："), "答案:")
				comment = strings.Join(rows[i:], "\n")
				break
			}
		}
	case "", "comment", "全文":
	default:
		return false
	}
	normalize := func(s string) string {
		s = strings.TrimSpace(s)
		if rule.Sensitive {
			return s
		}
		return strings.ToLower(s)
	}
	text := normalize(comment)
	has := func(s string) bool { return normalize(s) != "" && strings.Contains(text, normalize(s)) }
	if rule.Equals != nil && text != normalize(*rule.Equals) {
		return false
	}
	for _, s := range rule.All {
		if strings.TrimSpace(s) != "" && !has(s) {
			return false
		}
	}
	return (!slices.ContainsFunc(rule.Any, func(v string) bool { return strings.TrimSpace(v) != "" }) || slices.ContainsFunc(rule.Any, has)) && !slices.ContainsFunc(rule.None, has)
}

type pendingRequest struct {
	ID                       int
	Kind, Sub, Flag, Comment string
	User, Group              int64
	Created, Due             int64
	Decision, Reason         string
	Rule                     string
	Notify, Snapshot         bool
}

func (r pendingRequest) expired(now time.Time) bool {
	days := int64(1)
	if r.Snapshot && r.Due > 0 {
		days = 7
	}
	return now.Unix()-r.Created > days*86400
}

// 有些网关先推送不含答案的申请。用同群待审记录补全，避免拿空串命中兜底规则。
func (q *QQ) receiveRequest(data object, lookup LookupFunc) {
	id := number(field(data, "group_id"))
	if q.cfg.Features.Approvals && field(data, "request_type") == "group" && field(data, "sub_type") == "add" && (field(data, "flag") == "" || strings.TrimSpace(field(data, "comment")) == "") && q.allowedGroup(id) && slices.ContainsFunc(q.cfg.joinRules(id), func(r JoinRule) bool { return r.snapshot && r.candidate(id) }) {
		if !q.sweepGroup(q.ctx, lookup, id, number(field(data, "user_id"))) {
			select {
			case <-q.ctx.Done():
				return
			case <-time.After(1500 * time.Millisecond):
				q.sweepGroup(q.ctx, lookup, id, number(field(data, "user_id")))
			}
		}
		return
	}
	q.saveRequest(data, lookup)
}

func (q *QQ) requestPath() string {
	return filepath.Join(filepath.Dir(q.cfg.StatePath), "requests.json")
}
func (q *QQ) requests() ([]pendingRequest, error) {
	var list []pendingRequest
	b, e := os.ReadFile(q.requestPath())
	if os.IsNotExist(e) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	e = json.Unmarshal(b, &list)
	return list, e
}
func (q *QQ) saveRequest(data object, lookup LookupFunc) {
	r := pendingRequest{Kind: field(data, "request_type"), Sub: field(data, "sub_type"), User: number(field(data, "user_id")), Group: number(field(data, "group_id")), Flag: field(data, "flag"), Comment: clip(field(data, "comment"), 600), Created: time.Now().Unix()}
	if r.Flag == "" || r.User <= 0 || !(r.Kind == "friend" || r.Kind == "group" && (r.Sub == "invite" || r.Sub == "add")) {
		return
	}
	if r.Kind == "group" && r.Sub == "add" && !q.allowedGroup(r.Group) {
		return
	}
	q.requestMu.Lock()
	defer q.requestMu.Unlock()
	list, e := q.requests()
	if e != nil {
		return
	}
	r.ID = 1
	for _, old := range list {
		if old.Flag == r.Flag && old.Kind == r.Kind {
			return
		}
		r.ID = max(r.ID, old.ID+1)
	}
	if r.Sub == "add" && r.Kind == "group" && q.cfg.Features.Approvals {
		for _, rule := range q.cfg.joinRules(r.Group) {
			if len(rule.Users) > 0 && !slices.Contains(rule.Users, r.User) || !rule.candidate(r.Group) {
				continue
			}
			byID := slices.Contains(rule.Groups, r.Group)
			if rule.GroupName != "" || !byID && len(rule.GroupKeywords) > 0 {
				name := q.cachedName("group", r.Group)
				if name == "" {
					raw, _ := requestAPI(q.ctx, lookup, "get_group_info", object{"group_id": r.Group})
					if number(field(dict(raw), "group_id")) != r.Group {
						continue
					}
					name = field(dict(raw), "group_name")
					q.rememberName("group", r.Group, name)
				}
				if rule.GroupName != "" && rule.GroupName != name {
					continue
				}
				if !byID && len(rule.GroupKeywords) > 0 && !matchGroupName(name, rule.GroupKeywords) {
					continue
				}
			}
			if !rule.matches(field(data, "comment")) {
				continue
			}
			if rule.snapshot {
				r.Snapshot, r.Notify, r.Rule = true, rule.NotifyOwners, strings.TrimSpace(rule.Name)
				if r.Rule == "" {
					r.Rule = rule.Action
				}
			}
			if rule.Decision == "" {
				rule.Decision = map[string]string{"approve": "同意", "reject": "拒绝", "hold": "待定"}[rule.Action]
			}
			if rule.DelaySecs > 0 {
				rule.Delay = rule.DelaySecs
			}
			if rule.Decision != "同意" && rule.Decision != "拒绝" {
				break
			}
			r.Decision, r.Reason, r.Due = rule.Decision, rule.Reason, r.Created+int64(max(0, rule.Delay))
			break
		}
	}
	if r.Kind == "group" && r.Sub == "invite" && q.cfg.Features.Approvals && q.cfg.Features.OwnerInvites && slices.Contains(q.cfg.OwnerQQ, r.User) && q.allowedGroup(r.Group) {
		r.Snapshot, r.Notify, r.Rule = true, true, "管理员邀请"
		r.Decision, r.Due = "同意", r.Created
	}
	if r.Kind == "friend" && r.Comment != "" {
		q.directory.Store(fmt.Sprint("greeting", r.User), cacheName{strings.TrimSpace(r.Comment), time.Now().Add(24 * time.Hour)})
	}
	list = append(list, r)
	if saveJSON(q.requestPath(), list[max(0, len(list)-512):]) != nil {
		return
	}
	if r.Snapshot && r.Due > 0 && r.Due <= time.Now().Unix() {
		go q.reviewDue(q.ctx, lookup, r)
	} else if !r.Snapshot || r.Notify {
		q.notifyRequest(lookup, r, "收到 QQ 申请，请发 /a 申请 查看。")
	}
}
func (q *QQ) notifyRequest(lookup LookupFunc, r pendingRequest, msg string) {
	if !q.cfg.Features.Outbound {
		return
	}
	if r.Snapshot {
		msg = fmt.Sprintf("群 %d 申请 %d，规则「%s」。%s", r.Group, r.ID, r.Rule, msg)
	}
	for _, owner := range q.cfg.OwnerQQ {
		go dispatchText(q.ctx, lookup, 0, owner, msg)
		if !r.Snapshot {
			break
		}
	}
}

func (q *QQ) reviewDue(ctx context.Context, lookup LookupFunc, r pendingRequest) {
	if r.Snapshot {
		if v, ok := q.cfg.peer("group", r.Group); !ok || v.stale {
			return
		}
		if r.Sub == "invite" && (!q.cfg.Features.OwnerInvites || !slices.Contains(q.cfg.OwnerQQ, r.User) || !q.allowedGroup(r.Group)) {
			return
		}
	}
	q.review(ctx, lookup, "审批", fmt.Sprint(r.ID, " ", r.Decision, " ", r.Reason))
}

func pendingRow(row object) bool {
	switch strings.ToLower(strings.TrimSpace(field(row, "checked"))) {
	case "", "false", "0":
		return row["checked"] != true
	}
	return false
}

func (q *QQ) review(ctx context.Context, lookup LookupFunc, cmd, arg string) string {
	q.requestMu.Lock()
	defer q.requestMu.Unlock()
	list, e := q.requests()
	if e != nil {
		return "申请记录暂不可用。"
	}
	if cmd == "申请" {
		var lines []string
		for _, r := range list {
			if r.expired(time.Now()) || r.Due < 0 {
				continue
			}
			label := "好友"
			if r.Kind == "group" {
				label = fmt.Sprintf("群 %d 入群", r.Group)
				if r.Sub == "invite" {
					label = fmt.Sprintf("群 %d 邀请", r.Group)
				}
			}
			lines = append(lines, fmt.Sprintf("#%d %s 用户 %d %s", r.ID, label, r.User, r.Comment))
		}
		if len(lines) == 0 {
			return "没有待处理申请。"
		}
		return clip(strings.Join(lines, "\n"), 5000)
	}
	if !q.cfg.Features.Approvals {
		return "真实 QQ 审批未开启。"
	}
	key, arg := splitWord(arg)
	decision, reason := splitWord(arg)
	if decision != "同意" && decision != "拒绝" {
		return "请用 /a 审批 编号 同意 或 拒绝，后面可以加理由。"
	}
	for i, r := range list {
		if int64(r.ID) != number(key) || r.Due < 0 || r.expired(time.Now()) {
			continue
		}
		action := "set_friend_add_request"
		args := object{"flag": r.Flag, "approve": decision == "同意"}
		if r.Kind == "group" {
			if r.Sub == "add" && !q.allowedGroup(r.Group) {
				return "该群未授权。"
			}
			res, ok := requestAPI(ctx, lookup, "get_group_system_msg", object{"only_pending": true, "group_id": r.Group, "count": 100})
			items, _ := res.([]any)
			for _, key := range []string{"invited_requests", "join_requests", "requests"} {
				more, _ := dict(res)[key].([]any)
				items = append(items, more...)
			}
			if !ok || !slices.ContainsFunc(items, func(v any) bool {
				data := dict(v)
				requester := number(field(data, "requester_uin", "user_id"))
				if field(data, "flag") != r.Flag || !pendingRow(data) || number(field(data, "group_id")) != r.Group {
					return false
				}
				if r.Sub != "add" {
					if field(data, "sub_type") == "add" {
						return false
					}
					inviter := number(field(data, "invitor_uin", "inviter_uin", "inviter_id"))
					return inviter == r.User || !r.Snapshot && inviter == 0
				}
				if field(data, "sub_type") == "invite" || number(field(data, "invitor_uin", "inviter_uin", "inviter_id")) != 0 {
					return false
				}
				return requester == r.User || !r.Snapshot && field(data, "requester_uin", "user_id") == ""
			}) {
				return "未确认申请仍待处理，没有执行审批。"
			}
			action = "set_group_add_request"
			args["sub_type"] = r.Sub
			if decision == "拒绝" {
				args["reason"] = reason
			}
		}
		// 先记录尝试，超时或进程重启均不自动重放。
		list[i].Due = -1
		if saveJSON(q.requestPath(), list) != nil {
			return "无法保存审批状态，没有执行。"
		}
		if _, ok := requestAPI(ctx, lookup, action, args); !ok {
			return "QQ 未确认结果，请在客户端核对。"
		}
		if r.Notify {
			q.notifyRequest(lookup, r, "QQ 已确认"+decision+"。")
		}
		return "QQ 已确认审批。"
	}
	return "未找到有效的待办编号。"
}
func (q *QQ) Maintain(ctx context.Context, lookup LookupFunc) {
	go q.WatchJobs(ctx, lookup)
	if !q.cfg.Features.Approvals && !q.cfg.Features.Outbound {
		return
	}
	tick := time.NewTicker(5 * time.Second)
	var nextSweep time.Time
	maintenanceTicks := 0
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			maintenanceTicks = (maintenanceTicks + 1) % 3
			if q.cfg.Features.Outbound && maintenanceTicks == 0 {
				if len(q.cfg.OwnerQQ) == 1 && q.cfg.path != "" {
					file := filepath.Join(filepath.Dir(q.cfg.path), "stage", "rescue-notice")
					if os.Remove(file) == nil {
						sendJobMessage(ctx, lookup, q.cfg.OwnerQQ[0], "消息服务已自动恢复，QQ 已重新连接。")
					}
				}
				go q.checkCare(ctx, lookup, now)
			}
			if !q.cfg.Features.Approvals {
				continue
			}
			if !now.Before(nextSweep) {
				nextSweep = now.Add(30 * time.Second)
				q.sweepJoins(ctx, lookup)
			}
			q.requestMu.Lock()
			list, err := q.requests()
			q.requestMu.Unlock()
			if err != nil {
				continue
			}
			for _, r := range list {
				if r.Kind == "group" && r.Sub == "add" && r.Due > 0 && r.Due <= now.Unix() && !r.expired(now) && r.Decision != "" {
					q.reviewDue(ctx, lookup, r)
				}
			}
		}
	}
}

// 参照 QQ sweep_pending_group_join_requests，仅在既有授权群补齐遗漏的入群事件。
func (q *QQ) sweepJoins(ctx context.Context, lookup LookupFunc) {
	m := q.chat.sessions
	ids := q.cfg.AllowedGroups
	if q.cfg.ManagedGroups {
		m.mu.RLock()
		ids = slices.Clone(m.state.Groups)
		m.mu.RUnlock()
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		if !slices.ContainsFunc(q.cfg.joinRules(id), func(r JoinRule) bool { return r.candidate(id) }) {
			continue
		}
		q.sweepGroup(ctx, lookup, id, 0)
	}
}

func (q *QQ) sweepGroup(ctx context.Context, lookup LookupFunc, id, user int64) bool {
	if !q.cfg.Features.Approvals || !q.allowedGroup(id) {
		return false
	}
	raw, ok := requestAPI(ctx, lookup, "get_group_system_msg", object{"only_pending": true, "count": 50, "group_id": id})
	if !ok {
		return false
	}
	found := false
	items, _ := raw.([]any)
	for _, k := range []string{"join_requests", "requests"} {
		rows, _ := dict(raw)[k].([]any)
		items = append(items, rows...)
	}
	for _, v := range items {
		row := dict(v)
		if !pendingRow(row) || number(field(row, "group_id")) != id || number(field(row, "invitor_uin", "inviter_uin", "inviter_id")) != 0 || field(row, "sub_type") == "invite" {
			continue
		}
		sender := number(field(row, "requester_uin", "user_id"))
		if sender <= 0 || user > 0 && sender != user || field(row, "flag") == "" {
			continue
		}
		found = true
		q.saveRequest(object{"request_type": "group", "sub_type": "add", "group_id": id, "flag": field(row, "flag"), "user_id": sender, "comment": field(row, "message", "comment")}, lookup)
	}
	return found
}
