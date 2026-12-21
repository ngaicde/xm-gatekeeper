package main

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	tg "github.com/mymmrac/telego"
	"golang.org/x/text/unicode/norm"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type event struct {
	ID, Message                       int
	User, Chat, Contact, Target, Date int64
	Kind, Data, Query, Title          string
}

func compact(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, norm.NFKC.String(s))
}
func (a *app) hit(chat int64, kind, s string) (bool, error) {
	p := kind + "_keyword:" + number(chat) + ":"
	rows, e := a.db.Query("select substr(key,?) from runtime_state where substr(key,1,?)=?", len(p)+1, len(p), p)
	if e != nil {
		return false, e
	}
	defer rows.Close()
	text := compact(s)
	for rows.Next() {
		var k string
		if e = rows.Scan(&k); e != nil {
			return false, e
		}
		if key := compact(k); key != "" && strings.Contains(text, key) {
			return true, nil
		}
	}
	return false, rows.Err()
}
func (a *app) project(u tg.Update) (event, error) {
	v := event{ID: u.UpdateID}
	var who tg.User
	switch {
	case u.CallbackQuery != nil:
		q := u.CallbackQuery
		if q.Message == nil || len(q.Data) > 64 {
			return v, nil
		}
		v.Kind = "callback"
		v.Data = q.Data
		v.Query = q.ID
		v.User = q.From.ID
		v.Chat = q.Message.GetChat().ID
		v.Message = q.Message.GetMessageID()
		return v, nil
	case u.ChatJoinRequest != nil:
		j := u.ChatJoinRequest
		who = j.From
		v.Chat = j.Chat.ID
		v.Title = j.Chat.Title
		v.Date = j.Date * 1000
		v.Contact = j.UserChatID
		v.Kind = "request"
		if j.QueryID != "" {
			v.Kind = "review"
			v.Query = j.QueryID
		}
	case u.ChatMember != nil || u.MyChatMember != nil:
		m := u.ChatMember
		if m == nil {
			m = u.MyChatMember
		}
		if m.NewChatMember == nil || m.OldChatMember == nil {
			return v, nil
		}
		v.Chat = m.Chat.ID
		v.Title = m.Chat.Title
		v.Date = m.Date * 1000
		v.Contact = v.Chat
		who = m.NewChatMember.MemberUser()
		if u.MyChatMember != nil {
			v.Kind = "bot"
			v.Data = m.NewChatMember.MemberStatus()
			return v, nil
		}
		if !m.NewChatMember.MemberIsMember() {
			v.Kind = "left"
			v.User = who.ID
			return v, nil
		}
		if m.OldChatMember.MemberIsMember() || m.NewChatMember.MemberStatus() != "member" {
			return v, nil
		}
		v.Kind = "member"
		if m.From.ID != who.ID {
			v.Kind = "admitted"
		}
	case u.Message != nil || u.EditedMessage != nil:
		m := u.Message
		if m == nil {
			m = u.EditedMessage
		}
		v.Chat = m.Chat.ID
		v.Message = m.MessageID
		v.Date = m.Date * 1000
		if len(m.NewChatMembers) > 0 || m.LeftChatMember != nil {
			v.Kind = "cleanup"
			return v, nil
		}
		if m.From == nil || m.From.IsBot || m.SenderChat != nil {
			return v, nil
		}
		who = *m.From
		if v.Chat < 0 {
			text := m.Text + " " + m.Caption
			if m.Quote != nil {
				text += " " + m.Quote.Text
			}
			if m.Poll != nil {
				text += " " + m.Poll.Question
			}
			if m.ExternalReply != nil && m.ExternalReply.Poll != nil {
				text += " " + m.ExternalReply.Poll.Question
			}
			for _, entities := range [][]tg.MessageEntity{m.Entities, m.CaptionEntities} {
				for _, ent := range entities {
					if ent.Type == "text_link" {
						text += " " + ent.URL
					}
				}
			}
			hit, e := a.hit(v.Chat, "risk", text)
			if e != nil {
				return v, e
			}
			if hit {
				v.Kind = "risk"
			}
		}
		if v.Kind == "" && u.EditedMessage == nil && strings.HasPrefix(m.Text, "/") && len(m.Text) <= 512 {
			v.Kind = "command"
			v.Data = m.Text
			v.Title = m.Chat.Title
			if m.ReplyToMessage != nil && m.ReplyToMessage.From != nil && m.ReplyToMessage.ForumTopicCreated == nil {
				v.Target = m.ReplyToMessage.From.ID
			}
		}
	default:
		return v, nil
	}
	v.User = who.ID
	if who.IsBot {
		v.Kind = ""
		return v, nil
	}
	if v.Chat < 0 && v.Kind != "review" {
		hit, e := a.hit(v.Chat, "name", who.FirstName+" "+who.LastName+" @"+who.Username)
		if e != nil {
			return v, e
		}
		if hit {
			v.Kind = "nameban"
		}
	}
	return v, nil
}
func (a *app) accept(updates []tg.Update, poll bool) error {
	batch := make([]event, 0, len(updates))
	offset := 0
	for _, u := range updates {
		var sender *tg.User
		switch {
		case u.Message != nil:
			sender = u.Message.From
		case u.ChatJoinRequest != nil:
			sender = &u.ChatJoinRequest.From
		case u.CallbackQuery != nil:
			sender = &u.CallbackQuery.From
		case u.ChatMember != nil && u.ChatMember.NewChatMember != nil:
			member := u.ChatMember.NewChatMember.MemberUser()
			sender = &member
		}
		if sender != nil && !sender.IsBot && sender.ID > 0 {
			key := "username:" + number(sender.ID)
			if sender.Username == "" {
				if _, e := a.db.Exec("delete from runtime_state where key=?", key); e != nil {
					return e
				}
			} else {
				if _, e := a.db.Exec("insert into runtime_state values(?,?) on conflict(key) do update set value=excluded.value where json_extract(value,'$.username')<>? or json_extract(value,'$.seenAt')<?", key, encode(object{"username": strings.ToLower(sender.Username), "seenAt": now()}), strings.ToLower(sender.Username), now()-3600000); e != nil {
					return e
				}
			}
		}
		v, e := a.project(u)
		if e != nil {
			return e
		}
		if v.Kind == "review" {
			if e = a.bot.AnswerChatJoinRequestQuery(a.ctx, &tg.AnswerChatJoinRequestQueryParams{ChatJoinRequestQueryID: v.Query, Result: "queue"}); e != nil {
				log.Print("query queue failed")
			}
			v.Kind = ""
			v.Query = ""
		}
		if v.Kind != "" {
			batch = append(batch, v)
		}
		offset = max(offset, u.UpdateID+1)
	}
	tx, e := a.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	for _, v := range batch {
		res, e := tx.Exec("INSERT OR IGNORE INTO runtime_state VALUES(?,?)", "go_seen:"+strconv.Itoa(v.ID), number(now()))
		if e != nil {
			return e
		}
		if n, _ := res.RowsAffected(); n == 0 {
			continue
		}
		if _, e = tx.Exec("INSERT INTO inbox(update_id,payload_json,available_at,received_at) VALUES(?,?,?,?)", v.ID, encode(v), now(), now()); e != nil {
			return e
		}
	}
	if poll && offset > 0 {
		if _, e = tx.Exec("insert or replace into runtime_state values('poll_offset',?)", strconv.Itoa(offset)); e != nil {
			return e
		}
	}
	return tx.Commit()
}
func (a *app) poll(allowed []string) {
	for a.ctx.Err() == nil {
		var offset, count int
		if e := a.db.QueryRow("select coalesce((select value from runtime_state where key='poll_offset'),0),count(*) from inbox where status='pending'").Scan(&offset, &count); e != nil || count >= 1000 {
			time.Sleep(time.Second)
			continue
		}
		batch, e := a.bot.GetUpdates(a.ctx, &tg.GetUpdatesParams{Offset: offset, Timeout: 30, Limit: 50, AllowedUpdates: allowed})
		if e != nil || a.accept(batch, true) != nil {
			log.Print("poll failed")
			time.Sleep(3 * time.Second)
		}
	}
}
func (a *app) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if a.capURL != nil && (r.URL.Path == a.capURL.Path || strings.HasPrefix(r.URL.Path, a.capURL.Path+"/")) {
		a.cap(w, r)
		return
	}
	if a.hook == nil || r.URL.Path != a.hook.Path || r.Method != "POST" {
		http.NotFound(w, r)
		return
	}
	if a.secret == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Telegram-Bot-Api-Secret-Token")), []byte(a.secret)) != 1 {
		w.WriteHeader(403)
		return
	}
	body, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	var large *http.MaxBytesError
	if errors.As(e, &large) {
		w.WriteHeader(413)
		return
	}
	var u tg.Update
	var id struct {
		ID *int `json:"update_id"`
	}
	if e != nil || json.Unmarshal(body, &id) != nil || id.ID == nil || *id.ID < 0 || json.Unmarshal(body, &u) != nil {
		w.WriteHeader(400)
		return
	}
	if a.accept([]tg.Update{u}, false) != nil {
		w.WriteHeader(500)
		return
	}
	w.Write([]byte("ok"))
}
