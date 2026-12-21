package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	tg "github.com/mymmrac/telego"
	tu "github.com/mymmrac/telego/telegoutil"
	"strconv"
	"strings"
	"time"
)

func (a *app) restrict(chat, user, until int64, allow bool) error {
	p := tg.ChatPermissions{CanSendMessages: &allow, CanSendAudios: &allow, CanSendDocuments: &allow, CanSendPhotos: &allow, CanSendVideos: &allow, CanSendVideoNotes: &allow, CanSendVoiceNotes: &allow, CanSendPolls: &allow, CanSendOtherMessages: &allow, CanAddWebPagePreviews: &allow, CanInviteUsers: &allow, CanChangeInfo: &allow, CanPinMessages: &allow, CanManageTopics: &allow}
	return a.bot.RestrictChatMember(a.ctx, &tg.RestrictChatMemberParams{ChatID: tu.ID(chat), UserID: user, Permissions: p, UntilDate: until})
}
func (a *app) say(chat int64, s string) error {
	if s == "" {
		s = "—"
	}
	if len([]rune(s)) > 3800 {
		s = string([]rune(s)[:3800])
	}
	_, e := a.bot.SendMessage(a.ctx, &tg.SendMessageParams{ChatID: tu.ID(chat), Text: s})
	return e
}
func (a *app) role(chat, user int64) (string, error) {
	m, e := a.bot.GetChatMember(a.ctx, &tg.GetChatMemberParams{ChatID: tu.ID(chat), UserID: user})
	if e != nil {
		return "", e
	}
	if m.MemberStatus() == "creator" {
		return "owner", nil
	}
	if adm, ok := m.(*tg.ChatMemberAdministrator); ok {
		if adm.CanRestrictMembers || adm.CanInviteUsers {
			return "manager", nil
		}
		return "admin", nil
	}
	return "", nil
}
func (a *app) notify(chat int64, s string) {
	list, e := a.bot.GetChatAdministrators(a.ctx, &tg.GetChatAdministratorsParams{ChatID: tu.ID(chat)})
	if e != nil {
		return
	}
	for _, m := range list {
		u := m.MemberUser()
		if !u.IsBot {
			_ = a.say(u.ID, number(chat)+" · "+s)
		}
	}
}
func (a *app) risk(v event) error {
	g, e := a.group(v.Chat)
	if e == sql.ErrNoRows {
		return nil
	}
	if e != nil {
		return e
	}
	if !g.Enabled || !g.RiskControl && v.Kind == "risk" {
		return nil
	}
	role, e := a.role(v.Chat, v.User)
	if e != nil || role != "" {
		return e
	}
	if v.Message > 0 {
		a.remove(v.Chat, v.Message)
	}
	if v.Kind == "risk" {
		k := "risk_strike:" + number(v.Chat) + ":" + number(v.User)
		var raw string
		var strike struct{ N, At int64 }
		if a.db.QueryRow("select value from runtime_state where key=?", k).Scan(&raw) == nil {
			json.Unmarshal([]byte(raw), &strike)
		}
		if now()-strike.At < 60000 {
			return nil
		}
		if now()-strike.At > 30*86400000 {
			strike.N = 0
		}
		strike.N++
		if strike.N < 3 {
			if e = a.restrict(v.Chat, v.User, time.Now().Unix()+[]int64{0, 3600, 86400}[strike.N], false); e != nil {
				return e
			}
			_, e = a.db.Exec("insert or replace into runtime_state values(?,?)", k, encode(object{"n": strike.N, "at": now()}))
			return e
		}
	}
	if e = a.bot.BanChatMember(a.ctx, &tg.BanChatMemberParams{ChatID: tu.ID(v.Chat), UserID: v.User}); e != nil {
		return e
	}
	a.notify(v.Chat, "Banned "+number(v.User)+" · "+v.Kind)
	return nil
}
func (a *app) handle(v event) error {
	switch v.Kind {
	case "request", "member", "review":
		return a.join(v)
	case "risk", "nameban":
		return a.risk(v)
	case "cleanup":
		if g, e := a.group(v.Chat); e == nil && g.Enabled {
			a.remove(v.Chat, v.Message)
		}
	case "bot":
		_, e := a.db.Exec("insert or replace into known_chats values(?,?,'supergroup',?,?)", v.Chat, v.Title, v.Data, now())
		if e != nil {
			return e
		}
		if v.Data == "left" || v.Data == "kicked" {
			_, e = a.db.Exec("update groups set enabled=0 where chat_id=?", v.Chat)
		}
		return e
	case "admitted", "left":
		list, e := a.requests()
		if e != nil {
			return e
		}
		for _, r := range list {
			if r.User == v.User && r.Chat == v.Chat && (v.Kind == "left" || r.Kind == "request") {
				a.remove(r.Contact, r.Photo)
				a.remove(r.Contact, r.Prompt)
				return a.save(r, "external_resolution")
			}
		}
	case "callback":
		_ = a.bot.AnswerCallbackQuery(a.ctx, &tg.AnswerCallbackQueryParams{CallbackQueryID: v.Query})
		if v.Chat == v.User && strings.HasPrefix(v.Data, "a:/") {
			v.Data = v.Data[2:]
			if strings.HasPrefix(v.Data, "/group ") || strings.HasPrefix(v.Data, "/setup ") || strings.HasPrefix(v.Data, "/review ") {
				return a.command(v)
			}
			return nil
		}
		if strings.HasPrefix(v.Data, "l:") {
			v.Data = "/language " + v.Data[2:]
			return a.command(v)
		}
		if strings.HasPrefix(v.Data, "h:") {
			list, e := a.requests()
			if e != nil {
				return e
			}
			for _, r := range list {
				if r.ID == v.Data[2:] && r.User == v.User && r.Contact == v.Chat && ((r.Phase == "cap" && r.Prompt == v.Message) || (r.Phase == "answer" && r.Photo == v.Message)) {
					if e = a.save(r, "manual_review"); e != nil {
						return e
					}
					a.remove(v.Chat, v.Message)
					a.notify(r.Chat, "Review requested · /review")
					return nil
				}
			}
			return nil
		}
		return a.answer(v)
	case "command":
		return a.command(v)
	}
	return nil
}
func (a *app) command(v event) error {
	args := strings.Fields(v.Data)
	if len(args) == 0 {
		return nil
	}
	cmd, to, _ := strings.Cut(args[0], "@")
	if to != "" && !strings.EqualFold(to, a.me.Username) {
		return nil
	}
	args = args[1:]
	arg := func(i int) string {
		if i >= len(args) {
			return ""
		}
		return args[i]
	}
	private := v.Chat == v.User
	switch cmd {
	case "/whoami":
		return a.say(v.Chat, fmt.Sprintf("User %d · Chat %d", v.User, v.Chat))
	case "/start", "/help":
		if !private {
			return nil
		}
		if a.capURL != nil && strings.HasPrefix(arg(0), "cap_") {
			id := strings.TrimPrefix(arg(0), "cap_")
			var user int64
			if a.db.QueryRow("select user_id from join_requests where id=? and state='pending' and deadline_at>?", id, now()).Scan(&user) != nil || user != v.User {
				return nil
			}
			_, e := a.bot.SendMessage(a.ctx, &tg.SendMessageParams{ChatID: tu.ID(v.Chat), Text: "XM Gatekeeper", ReplyMarkup: tu.InlineKeyboard([]tg.InlineKeyboardButton{{Text: "Verify", WebApp: &tg.WebAppInfo{URL: a.capURL.String() + "?request=" + id}}})})
			return e
		}
		return a.say(v.Chat, "Use your verification button to begin.\n/language · /whoami\nAdmins: /setup in the group, then /group <chat ID> here.\n/status /review /settings /raid /keywords /bannames /audit")
	case "/language":
		if !private {
			return nil
		}
		if a.messages[arg(0)] == nil {
			_, e := a.bot.SendMessage(a.ctx, &tg.SendMessageParams{ChatID: tu.ID(v.Chat), Text: "Language", ReplyMarkup: tu.InlineKeyboard([]tg.InlineKeyboardButton{{Text: "繁體中文", CallbackData: "l:zh-TW"}, {Text: "简体中文", CallbackData: "l:zh-CN"}, {Text: "English", CallbackData: "l:en"}})})
			return e
		}
		_, e := a.db.Exec("insert into user_preferences(user_id,locale,last_seen_at) values(?,?,?) on conflict(user_id) do update set locale=excluded.locale,last_seen_at=excluded.last_seen_at", v.User, arg(0), now())
		if e != nil {
			return e
		}
		return a.say(v.Chat, a.messages[arg(0)]["lang.set"])
	case "/setup", "/group", "/settings", "/raid", "/keywords", "/bannames", "/review", "/status", "/audit", "/ban", "/mute", "/unban":
	default:
		return nil
	}
	chat := v.Chat
	key := "go_admin:" + number(v.User)
	if private {
		if cmd == "/group" || cmd == "/setup" {
			chat, _ = strconv.ParseInt(arg(0), 10, 64)
		} else {
			chat = 0
			a.db.QueryRow("select value from runtime_state where key=?", key).Scan(&chat)
		}
		if chat >= 0 {
			return a.groups(v.User)
		}
	} else if cmd != "/setup" && cmd != "/ban" && cmd != "/mute" && cmd != "/unban" {
		return nil
	}
	role, e := a.role(chat, v.User)
	if e != nil {
		return e
	}
	if role != "owner" && role != "manager" {
		return nil
	}
	if cmd == "/setup" {
		if role != "owner" {
			return a.say(v.Chat, "The group owner must run /setup.")
		}
		s := defaults()
		s.Label = v.Title
		_, e = a.db.Exec("insert into groups(chat_id,owner_user_id,enabled,settings_json,owner_checked_at,updated_at) values(?,?,1,?,?,?) on conflict(chat_id) do update set enabled=1,owner_user_id=excluded.owner_user_id,owner_checked_at=excluded.owner_checked_at", chat, v.User, encode(s), now(), now())
		if e != nil {
			return e
		}
	}
	g, e := a.group(chat)
	if e == sql.ErrNoRows {
		return a.say(v.Chat, "Run /setup in your group first.")
	}
	if e != nil {
		return e
	}
	reply := a.localized(v.User, "Updated.", "已更新。", "已更新。")
	switch cmd {
	case "/group", "/setup":
		_, e = a.db.Exec("insert or replace into runtime_state values(?,?)", key, number(chat))
		reply = fmt.Sprintf("Selected %s (%d). /settings · /review · /status", g.Label, chat)
	case "/status":
		reply = fmt.Sprintf("%s (%d) · enabled %t · raid %t", g.Label, chat, g.Enabled, g.Raid)
	case "/raid":
		if arg(0) != "on" && arg(0) != "off" {
			return a.say(v.Chat, "/raid on | off")
		}
		_, e = a.db.Exec("update groups set raid_mode=?,updated_at=? where chat_id=?", arg(0) == "on", now(), chat)
	case "/settings":
		if len(args) < 2 {
			return a.say(v.Chat, encode(g.settings)+"\n/settings <key> <value>")
		}
		if !g.set(arg(0), strings.Join(args[1:], " ")) {
			return a.say(v.Chat, "Invalid setting or value.")
		}
		_, e = a.db.Exec("update groups set enabled=?,settings_json=?,settings_version=settings_version+1,updated_at=? where chat_id=?", g.Enabled, encode(g.settings), now(), chat)
	case "/keywords", "/bannames":
		p := "risk_keyword:"
		if cmd == "/bannames" {
			p = "name_keyword:"
		}
		p += number(chat) + ":"
		if len(args) >= 2 {
			k := strings.ToLower(strings.Join(args[1:], " "))
			if len([]rune(compact(k))) < 2 {
				return a.say(v.Chat, "Keyword too short.")
			}
			switch arg(0) {
			case "add":
				_, e = a.db.Exec("insert or ignore into runtime_state values(?,?)", p+k, encode(object{"by": v.User, "at": now()}))
			case "remove":
				_, e = a.db.Exec("delete from runtime_state where key=?", p+k)
			default:
				return a.say(v.Chat, cmd+" add | remove <keyword>")
			}
		} else {
			return a.report(v.Chat, cmd+" add | remove <keyword>", "select substr(key,?) from runtime_state where substr(key,1,?)=?", len(p)+1, len(p), p)
		}
	case "/audit":
		return a.report(v.Chat, "Recent activity", "select action||' · '||reason_code||' · '||coalesce(subject_user_id,'') from audit_events where chat_id=? order by id desc limit 20", chat)
	case "/review":
		if len(args) != 2 || arg(0) != "approve" && arg(0) != "decline" && arg(0) != "retry" {
			return a.reviews(v.User, chat)
		}
		list, err := a.requests()
		if err != nil {
			return err
		}
		reply = "No matching open review."
		for _, r := range list {
			if r.Chat == chat && r.ID == arg(1) && r.Phase == "manual_review" {
				if arg(0) == "retry" {
					if g.Raid || !g.Enabled {
						return a.say(v.Chat, "Resume verification first.")
					}
					r.Attempt = 1
					r.Skips = 0
					r.Round = 1
					r.Used = nil
					r.Photo = 0
					r.Prompt = 0
					phase := "photo"
					r.Deadline = now() + g.ChallengeTimeoutSec*1000
					if a.capURL != nil {
						phase = "prompt"
						r.Deadline = now() + g.RequestLifetimeMin*60000
						if _, err = a.db.Exec("delete from cap_sessions where request_id=?", r.ID); err != nil {
							return err
						}
					}
					if r.Kind == "member" {
						phase = "mute"
					}
					e = a.save(r, phase)
				} else {
					e = a.save(r, arg(0))
				}
				reply = "Decision queued."
			}
		}
	case "/ban", "/mute", "/unban":
		target := v.Target
		duration := time.Hour
		specified := false
		for _, word := range args {
			if cmd == "/mute" && strings.ContainsAny(word, "smh") && !strings.HasPrefix(word, "@") {
				d, err := time.ParseDuration(word)
				if err != nil || d < time.Minute || d > 365*24*time.Hour {
					return a.say(v.Chat, "Use a duration such as 30m or 2h.")
				}
				duration = d
				continue
			}
			if specified {
				return a.say(v.Chat, "Specify one target only.")
			}
			specified = true
			if strings.HasPrefix(word, "@") {
				username := strings.ToLower(word[1:])
				var matches int
				if err := a.db.QueryRow("select count(*),coalesce(min(substr(key,10)),0) from runtime_state where key glob 'username:*' and json_extract(value,'$.username')=? and json_extract(value,'$.seenAt')>?", username, now()-2592000000).Scan(&matches, &target); err != nil || matches != 1 {
					return a.say(v.Chat, "Cannot resolve that username.")
				}
				m, err := a.bot.GetChatMember(a.ctx, &tg.GetChatMemberParams{ChatID: tu.ID(chat), UserID: target})
				if err != nil || !strings.EqualFold(m.MemberUser().Username, username) {
					return a.say(v.Chat, "Cannot confirm that username.")
				}
			} else {
				var err error
				target, err = strconv.ParseInt(word, 10, 64)
				if err != nil {
					return a.say(v.Chat, "Invalid target.")
				}
			}
		}
		if target <= 0 || target == a.me.ID {
			return a.say(v.Chat, "Reply to a message or supply a numeric user ID.")
		}
		protected, err := a.role(chat, target)
		if err != nil {
			return err
		}
		if protected != "" {
			return nil
		}
		switch cmd {
		case "/ban":
			e = a.bot.BanChatMember(a.ctx, &tg.BanChatMemberParams{ChatID: tu.ID(chat), UserID: target})
		case "/mute":
			e = a.restrict(chat, target, time.Now().Add(duration).Unix(), false)
		case "/unban":
			e = a.bot.UnbanChatMember(a.ctx, &tg.UnbanChatMemberParams{ChatID: tu.ID(chat), UserID: target, OnlyIfBanned: true})
		}
		if e == nil && cmd == "/ban" {
			a.notify(chat, "Banned "+number(target))
		}
	}
	if e != nil {
		return e
	}
	_, e = a.db.Exec("insert into audit_events(chat_id,actor_user_id,action,reason_code,correlation_id,created_at) values(?,?,?,'admin',?,?)", chat, v.User, cmd, token(), now())
	if e != nil {
		return e
	}
	return a.say(v.Chat, reply)
}
func (a *app) report(chat int64, title, sql string, args ...any) error {
	rows, e := a.db.Query(sql, args...)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var line string
		if e = rows.Scan(&line); e != nil {
			return e
		}
		title += "\n" + line
	}
	if e = rows.Err(); e != nil {
		return e
	}
	return a.say(chat, title)
}
func (g *group) set(k, v string) bool {
	switch k {
	case "enabled", "riskControl", "quarantine":
		if v != "on" && v != "off" {
			return false
		}
		*map[string]*bool{"enabled": &g.Enabled, "riskControl": &g.RiskControl, "quarantine": &g.Quarantine}[k] = v == "on"
	case "label":
		if len(v) > 128 {
			return false
		}
		g.Label = v
	case "timezone":
		if _, e := time.LoadLocation(v); e != nil {
			return false
		}
		g.Timezone = v
	case "helpLocale":
		if v != "en" && v != "zh-HK" && v != "zh-TW" && v != "zh-CN" {
			return false
		}
		g.HelpLocale = v
	default:
		spec, ok := map[string]struct {
			p      *int64
			lo, hi int64
		}{"attempts": {&g.Attempts, 1, 3}, "attemptWindowMin": {&g.AttemptWindowMin, 5, 60}, "requestLifetimeMin": {&g.RequestLifetimeMin, 1, 60}, "challengeTimeoutSec": {&g.ChallengeTimeoutSec, 60, 600}, "reviewExpiryDays": {&g.ReviewExpiryDays, 1, 14}, "burstThreshold": {&g.BurstThreshold, 5, 200}, "approvalsPerMinute": {&g.ApprovalsPerMinute, 1, 60}, "auditRetentionDays": {&g.AuditRetentionDays, 1, 30}}[k]
		n, e := strconv.ParseInt(v, 10, 64)
		if !ok || e != nil || n < spec.lo || n > spec.hi {
			return false
		}
		*spec.p = n
	}
	return true
}
