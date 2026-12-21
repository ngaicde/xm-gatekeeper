package main

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	tg "github.com/mymmrac/telego"
	tu "github.com/mymmrac/telego/telegoutil"
	"log"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

type board struct {
	Hash           string
	ItemIDs        []string
	AnswerPosition int
	Question       struct{ ItemID, Kind string }
}

func (a *app) loadBoards() error {
	raw, e := os.ReadFile(filepath.Join(a.assets, "manifest.json"))
	if e != nil {
		return e
	}
	var assets struct {
		Items []struct {
			ID, Approval, SHA256, LocalRelativePath string
			Labels                                  map[string]string
		}
	}
	if e = json.Unmarshal(raw, &assets); e != nil {
		return e
	}
	a.labels = map[string]map[string]string{}
	var fingerprint [][2]string
	for _, i := range assets.Items {
		if i.Approval == "approved" {
			if !filepath.IsLocal(i.LocalRelativePath) {
				return errors.New("unsafe asset path")
			}
			b, e := os.ReadFile(filepath.Join(a.assets, i.LocalRelativePath))
			if e != nil || digest(b) != i.SHA256 {
				return errors.New("asset hash mismatch")
			}
			a.labels[i.ID] = i.Labels
			fingerprint = append(fingerprint, [2]string{i.ID, i.SHA256})
		}
	}
	sort.Slice(fingerprint, func(i, j int) bool { return fingerprint[i][0] < fingerprint[j][0] })
	var bank struct {
		Version           int
		AssetsFingerprint string
		Entries           []board
	}
	raw, e = os.ReadFile(filepath.Join(a.assets, "board-bank/manifest.json"))
	if e != nil {
		return e
	}
	if json.Unmarshal(raw, &bank) != nil || bank.Version != 1 || bank.AssetsFingerprint != digest([]byte(encode(fingerprint))) || len(fingerprint) < 8 {
		return errors.New("stale bank")
	}
	seen := map[string]bool{}
	targets := map[string]bool{}
	for _, b := range bank.Entries {
		if len(b.ItemIDs) != 6 || b.AnswerPosition < 0 || b.AnswerPosition > 5 || b.ItemIDs[b.AnswerPosition] != b.Question.ItemID || seen[b.Hash] {
			return errors.New("invalid board")
		}
		seen[b.Hash] = true
		targets[b.Question.ItemID] = true
		for j, id := range b.ItemIDs {
			if a.labels[id] == nil || slices.Contains(b.ItemIDs[:j], id) {
				return errors.New("invalid choices")
			}
		}
		if _, e = a.image(b); e != nil {
			return e
		}
	}
	if len(targets) != len(fingerprint) {
		return errors.New("missing targets")
	}
	a.boards = bank.Entries
	raw, _ = files.ReadFile("messages.json")
	return json.Unmarshal(raw, &a.messages)
}
func (a *app) image(b board) ([]byte, error) {
	if len(b.Hash) != 64 || strings.ContainsAny(b.Hash, "/\\") {
		return nil, errors.New("bad hash")
	}
	data, e := os.ReadFile(filepath.Join(a.assets, "board-bank", b.Hash+".jpg"))
	if e != nil || len(data) < 2 || len(data) > 1<<20 || data[0] != 255 || data[1] != 216 || digest(data) != b.Hash {
		return nil, errors.New("invalid board image")
	}
	return data, nil
}

type settings struct {
	HelpLocale          string `json:"helpLocale"`
	Label               string `json:"label"`
	Timezone            string `json:"timezone"`
	Attempts            int64  `json:"attempts"`
	AttemptWindowMin    int64  `json:"attemptWindowMin"`
	RequestLifetimeMin  int64  `json:"requestLifetimeMin"`
	ChallengeTimeoutSec int64  `json:"challengeTimeoutSec"`
	ReviewExpiryDays    int64  `json:"reviewExpiryDays"`
	BurstThreshold      int64  `json:"burstThreshold"`
	ApprovalsPerMinute  int64  `json:"approvalsPerMinute"`
	AuditRetentionDays  int64  `json:"auditRetentionDays"`
	Quarantine          bool   `json:"quarantine"`
	RiskControl         bool   `json:"riskControl"`
}

func defaults() settings { return settings{"en", "", "UTC", 2, 15, 1, 60, 7, 20, 10, 30, true, true} }

type group struct {
	settings
	Enabled, Raid bool
}

func (a *app) group(id int64) (group, error) {
	g := group{settings: defaults()}
	var raw string
	e := a.db.QueryRow("select enabled,raid_mode,settings_json from groups where chat_id=?", id).Scan(&g.Enabled, &g.Raid, &raw)
	if e == nil {
		e = json.Unmarshal([]byte(raw), &g.settings)
	}
	return g, e
}

type request struct {
	ID, Kind, Phase, Locale, Answer                string
	Chat, User, Contact, Deadline                  int64
	Round, Attempt, Skips, Photo, Prompt, Failures int
	Used                                           []string
	Options                                        []string
	Next                                           int64
}

func (r request) state() string {
	switch r.Phase {
	case "approve":
		return "approval_pending"
	case "decline":
		return "decline_pending"
	case "photo", "answer":
		return "challenging"
	case "manual_review", "approved", "declined", "external_resolution":
		return r.Phase
	}
	return "pending"
}
func (a *app) save(r request, phase string) error {
	if r.Phase != phase {
		r.Failures = 0
		r.Next = 0
	}
	r.Phase = phase
	tx, e := a.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.Exec("update join_requests set state=?,deadline_at=?,updated_at=?,revision=revision+1,prompt_message_id=? where id=?", r.state(), r.Deadline, now(), r.Prompt, r.ID); e != nil {
		return e
	}
	if slices.Contains([]string{"approved", "declined", "external_resolution"}, phase) {
		_, e = tx.Exec("delete from runtime_state where key=?", "go_req:"+r.ID)
	} else {
		_, e = tx.Exec("insert or replace into runtime_state values(?,?)", "go_req:"+r.ID, encode(r))
	}
	if e != nil {
		return e
	}
	if _, e = tx.Exec("insert into audit_events(chat_id,subject_user_id,action,reason_code,correlation_id,created_at) values(?,?,?,?,?,?)", r.Chat, r.User, "verification", phase, r.ID, now()); e != nil {
		return e
	}
	return tx.Commit()
}
func (a *app) requests() ([]request, error) {
	rows, e := a.db.Query("select value from runtime_state where key glob 'go_req:*' order by rowid")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var list []request
	for rows.Next() {
		var raw string
		var r request
		if e = rows.Scan(&raw); e != nil {
			return nil, e
		}
		if e = json.Unmarshal([]byte(raw), &r); e != nil {
			return nil, e
		}
		list = append(list, r)
	}
	return list, rows.Err()
}
func (a *app) join(v event) error {
	g, e := a.group(v.Chat)
	if e == sql.ErrNoRows {
		return nil
	}
	if e != nil {
		return e
	}
	if !g.Enabled || v.Kind == "member" && !g.Quarantine {
		return nil
	}
	var count int
	if e = a.db.QueryRow("select count(*) from join_requests where source_update_id=? or (chat_id=? and user_id=? and (state in ('pending','challenging','approval_pending','manual_review','decline_pending') or (state='approved' and updated_at>?)))", v.ID, v.Chat, v.User, now()-60000).Scan(&count); e != nil || count > 0 {
		return e
	}
	if e = a.db.QueryRow("select count(*) from join_requests where chat_id=? and created_at>?", v.Chat, now()-60000).Scan(&count); e != nil {
		return e
	}
	if int64(count) >= g.BurstThreshold {
		g.Raid = true
		if _, e = a.db.Exec("update groups set raid_mode=1 where chat_id=?", v.Chat); e != nil {
			return e
		}
	}
	r := request{ID: token(), Chat: v.Chat, User: v.User, Contact: v.Contact, Kind: v.Kind, Round: 1, Attempt: 1, Locale: g.HelpLocale, Deadline: v.Date + g.ChallengeTimeoutSec*1000, Phase: "photo"}
	if a.capURL != nil {
		r.Phase = "prompt"
		r.Deadline = v.Date + g.RequestLifetimeMin*60000
	}
	if r.Kind == "review" {
		r.Kind = "request"
		r.Phase = "manual_review"
	}
	var active, prior int
	if e = a.db.QueryRow("select count(*) from join_requests where state in ('pending','challenging')").Scan(&active); e != nil {
		return e
	}
	if e = a.db.QueryRow("select count(*) from join_requests where user_id=? and created_at>?", v.User, now()-600000).Scan(&prior); e != nil {
		return e
	}
	if g.Raid || prior >= 5 || active >= a.maxActive {
		r.Phase = "manual_review"
	}
	if r.Kind == "member" {
		if r.Phase == "manual_review" {
			r.Phase = "hold"
		} else {
			r.Phase = "mute"
		}
	}
	a.db.QueryRow("select locale from user_preferences where user_id=? and locale is not null", r.User).Scan(&r.Locale)
	if a.messages[r.Locale] == nil {
		r.Locale = "en"
	}
	tx, e := a.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	_, e = tx.Exec(`insert into join_requests(id,chat_id,user_id,contact_chat_id,request_date,source_update_id,generation,state,deadline_at,created_at,updated_at,kind)
 select ?,?,?,?,?,?,coalesce(max(generation),0)+1,?,?,?,?,? from join_requests where chat_id=? and user_id=?`, r.ID, r.Chat, r.User, r.Contact, v.Date, v.ID, r.state(), r.Deadline, now(), now(), r.Kind, r.Chat, r.User)
	if e != nil {
		return e
	}
	if _, e = tx.Exec("insert into runtime_state values(?,?)", "go_req:"+r.ID, encode(r)); e != nil {
		return e
	}
	return tx.Commit()
}
func (a *app) text(r request, k string) string { return a.messages[r.Locale][k] }
func (a *app) sendPhoto(r request, g group) error {
	var choices []board
	for _, b := range a.boards {
		if !slices.Contains(r.Used, b.Question.ItemID) {
			choices = append(choices, b)
		}
	}
	if len(choices) == 0 {
		return a.save(r, "manual_review")
	}
	i, e := rand.Int(rand.Reader, big.NewInt(int64(len(choices))))
	if e != nil {
		return e
	}
	b := choices[i.Int64()]
	data, e := a.image(b)
	if e != nil {
		return e
	}
	id := b.Question.ItemID
	r.Used = append(r.Used, id)
	question := strings.ReplaceAll(a.text(r, "challenge.identify"), "{item}", a.labels[id][r.Locale])
	if b.Question.Kind == "function" && a.text(r, "fn."+id) != "" {
		question = a.text(r, "fn."+id)
	}
	total := 2
	if a.capURL != nil && r.Kind == "request" {
		total = 1
	}
	caption := strings.NewReplacer("{round}", fmt.Sprint(r.Round), "{total}", fmt.Sprint(total), "{question}", question, "{group}", g.Label).Replace(a.text(r, "challenge.caption"))
	var buttons []tg.InlineKeyboardButton
	r.Options = nil
	for j := 0; j < 6; j++ {
		key := "c:" + token()
		hash := digest([]byte(key))
		r.Options = append(r.Options, hash)
		if j == b.AnswerPosition {
			r.Answer = hash
		}
		buttons = append(buttons, tg.InlineKeyboardButton{Text: string(rune('A' + j)), CallbackData: key})
	}
	rows := [][]tg.InlineKeyboardButton{buttons[:3], buttons[3:]}
	if r.Skips < 3 {
		key := "s:" + token()
		r.Options = append(r.Options, digest([]byte(key)))
		rows = append(rows, []tg.InlineKeyboardButton{{Text: a.text(r, "btn.skip"), CallbackData: key}})
	}
	rows = append(rows, []tg.InlineKeyboardButton{{Text: a.text(r, "btn.help"), CallbackData: "h:" + r.ID}})
	msg, e := a.bot.SendPhoto(a.ctx, &tg.SendPhotoParams{ChatID: tu.ID(r.Contact), Photo: tu.FileFromBytes(data, "board.jpg"), Caption: caption, ReplyMarkup: tu.InlineKeyboard(rows...)})
	if e != nil {
		return e
	}
	r.Photo = msg.MessageID
	return a.save(r, "answer")
}
func (a *app) answer(v event) error {
	list, e := a.requests()
	if e != nil {
		return e
	}
	hash := digest([]byte(v.Data))
	for _, r := range list {
		if r.Phase != "answer" || r.User != v.User || r.Contact != v.Chat || r.Photo != v.Message || r.Deadline <= now() || !slices.Contains(r.Options, hash) {
			continue
		}
		g, e := a.group(r.Chat)
		if e != nil {
			return e
		}
		phase := "photo"
		if !g.Enabled || g.Raid {
			phase = "manual_review"
		} else if strings.HasPrefix(v.Data, "s:") {
			if r.Skips >= 3 {
				return nil
			}
			r.Skips++
		} else if hash != r.Answer {
			if int64(r.Attempt) >= g.Attempts {
				phase = "decline"
			} else {
				r.Attempt++
				r.Round = 1
			}
		} else if r.Round == 2 || a.capURL != nil && r.Kind == "request" {
			phase = "approve"
		} else {
			r.Round++
		}
		r.Options = nil
		r.Answer = ""
		r.Photo = 0
		if e = a.save(r, phase); e != nil {
			return e
		}
		a.remove(v.Chat, v.Message)
		return nil
	}
	return nil
}
func (a *app) remove(chat int64, msg int) {
	if msg > 0 {
		_ = a.bot.DeleteMessage(a.ctx, &tg.DeleteMessageParams{ChatID: tu.ID(chat), MessageID: msg})
	}
}
func (a *app) advance(r request) error {
	g, e := a.group(r.Chat)
	if e != nil {
		return e
	}
	if r.Phase == "manual_review" {
		if now() > r.Deadline+g.ReviewExpiryDays*86400000 {
			return a.save(r, "external_resolution")
		}
		return nil
	}
	if !g.Enabled || g.Raid && r.Phase != "hold" && r.Phase != "mute" && r.Phase != "approve" && r.Phase != "decline" {
		return a.save(r, "manual_review")
	}
	if r.Phase == "cap" {
		var passed sql.NullInt64
		err := a.db.QueryRow("select passed_at from cap_sessions where request_id=?", r.ID).Scan(&passed)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		if passed.Valid {
			r.Deadline = passed.Int64 + g.ChallengeTimeoutSec*1000
			a.db.QueryRow("select locale from user_preferences where user_id=? and locale is not null", r.User).Scan(&r.Locale)
			a.remove(r.Contact, r.Prompt)
			r.Prompt = 0
			return a.save(r, "photo")
		}
	}
	if r.Phase != "approve" && r.Phase != "decline" && now() >= r.Deadline {
		var issue int64
		if err := a.db.QueryRow("select coalesce((select value from runtime_state where key='verification_service_issue_at'),0)").Scan(&issue); err != nil {
			return err
		}
		if issue < r.Deadline-max(g.ChallengeTimeoutSec*1000, g.RequestLifetimeMin*60000) && (r.Phase == "answer" || r.Phase == "cap") && now()-r.Deadline < 30000 && r.Failures == 0 {
			a.remove(r.Contact, r.Photo)
			a.remove(r.Contact, r.Prompt)
			return a.save(r, "decline")
		}
		return a.save(r, "manual_review")
	}
	switch r.Phase {
	case "mute", "hold":
		if e = a.restrict(r.Chat, r.User, 0, false); e != nil {
			return e
		}
		if g.Raid || r.Phase == "hold" {
			return a.save(r, "manual_review")
		}
		if a.capURL != nil {
			return a.save(r, "prompt")
		}
		return a.save(r, "photo")
	case "prompt":
		b := tg.InlineKeyboardButton{Text: a.text(r, "cap.start")}
		if r.Kind == "member" {
			b.URL = "https://t.me/" + a.me.Username + "?startapp=cap_" + r.ID
			if !a.me.HasMainWebApp {
				b.URL = "https://t.me/" + a.me.Username + "?start=cap_" + r.ID
			}
		} else {
			b.WebApp = &tg.WebAppInfo{URL: a.capURL.String() + "?request=" + r.ID}
		}
		m, e := a.bot.SendMessage(a.ctx, &tg.SendMessageParams{ChatID: tu.ID(r.Contact), Text: fmt.Sprintf("XM Gatekeeper · %d\n%s", r.User, a.text(r, "cap.prompt")), ReplyMarkup: tu.InlineKeyboard([]tg.InlineKeyboardButton{b}, []tg.InlineKeyboardButton{{Text: a.text(r, "btn.help"), CallbackData: "h:" + r.ID}})})
		if e != nil {
			return e
		}
		r.Prompt = m.MessageID
		return a.save(r, "cap")
	case "photo":
		return a.sendPhoto(r, g)
	case "approve":
		var n int64
		if e = a.db.QueryRow("select count(*) from join_requests where chat_id=? and state='approved' and updated_at>?", r.Chat, now()-60000).Scan(&n); e != nil || n >= g.ApprovalsPerMinute {
			return e
		}
		if r.Kind == "member" {
			e = a.restrict(r.Chat, r.User, 0, true)
		} else {
			e = a.bot.ApproveChatJoinRequest(a.ctx, &tg.ApproveChatJoinRequestParams{ChatID: tu.ID(r.Chat), UserID: r.User})
		}
		if e != nil {
			return e
		}
		return a.save(r, "approved")
	case "decline":
		if r.Kind == "member" {
			e = a.bot.BanChatMember(a.ctx, &tg.BanChatMemberParams{ChatID: tu.ID(r.Chat), UserID: r.User, UntilDate: time.Now().Unix() + 60})
		} else {
			e = a.bot.DeclineChatJoinRequest(a.ctx, &tg.DeclineChatJoinRequestParams{ChatID: tu.ID(r.Chat), UserID: r.User})
		}
		if e != nil {
			return e
		}
		return a.save(r, "declined")
	}
	return nil
}
func (a *app) tick() {
	if now() > a.cleanupAt {
		a.cleanupAt = now() + 3600000
		for _, q := range []string{
			"delete from runtime_state where key glob 'username:*' and json_extract(value,'$.seenAt')<=?-2592000000",
			"delete from runtime_state where key glob 'go_seen:*' and cast(value as integer)<?-172800000",
			"delete from runtime_state where key glob 'risk_strike:*' and json_valid(value) and json_extract(value,'$.at')<?-2592000000",
			"delete from audit_events where created_at<?-86400000*coalesce((select json_extract(settings_json,'$.auditRetentionDays') from groups where groups.chat_id=audit_events.chat_id),30)",
			"delete from join_requests where state in ('approved','declined','superseded','external_resolution','expired') and updated_at<?-2592000000",
			"delete from inbox where status='dead' and received_at<?-86400000",
			"delete from action_tokens where expires_at<?", "delete from callback_tokens where expires_at<?", "delete from resume_tokens where expires_at<?", "delete from cap_nonces where expires_at<?", "delete from limits where expires_at<?", "delete from attempts where started_at<?-86400000",
		} {
			if _, err := a.db.Exec(q, now()); err != nil {
				log.Print("retention failed")
			}
		}
	}

	for i := 0; i < 50; i++ {
		var v event
		var raw string
		var id int
		e := a.db.QueryRow("select update_id,payload_json from inbox where status='pending' and available_at<=? order by update_id limit 1", now()).Scan(&id, &raw)
		if e != nil {
			break
		}
		if json.Unmarshal([]byte(raw), &v) != nil || v.Kind == "" {
			log.Print("unknown inbox format")
			break
		}
		if e = a.handle(v); e != nil {
			log.Print("retry ", v.Kind)
			_, e = a.db.Exec("update inbox set attempts=attempts+1,available_at=?,status=case when attempts>=4 then 'dead' else 'pending' end where update_id=?", now()+3000, id)
		} else {
			_, e = a.db.Exec("delete from inbox where update_id=?", id)
		}
		if e != nil {
			break
		}
	}
	list, e := a.requests()
	if e != nil {
		log.Print("request read failed")
		return
	}
	for _, r := range list {
		if r.Next > now() {
			continue
		}
		if e = a.advance(r); e != nil {
			a.issue()
			log.Print("delivery failed ", r.Phase)
			r.Failures++
			r.Next = now() + int64(1000<<min(5, r.Failures))
			if r.Failures >= 8 {
				e = a.save(r, "manual_review")
			} else {
				e = a.save(r, r.Phase)
			}
			if e != nil {
				log.Print("state write failed")
			}
		}
	}
}
