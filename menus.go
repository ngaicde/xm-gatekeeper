package main

import (
	"fmt"
	tg "github.com/mymmrac/telego"
	tu "github.com/mymmrac/telego/telegoutil"
	"strings"
)

func (a *app) localized(user int64, en, tw, cn string) string {
	var locale string
	a.db.QueryRow("select locale from user_preferences where user_id=?", user).Scan(&locale)
	switch locale {
	case "zh-TW", "zh-HK":
		return tw
	case "zh-CN":
		return cn
	}
	return en
}
func (a *app) panel(user int64, title string, rows [][]tg.InlineKeyboardButton) error {
	if len(rows) == 0 {
		return a.say(user, title)
	}
	_, e := a.bot.SendMessage(a.ctx, &tg.SendMessageParams{ChatID: tu.ID(user), Text: title, ReplyMarkup: tu.InlineKeyboard(rows...)})
	return e
}
func shortcut(title, cmd string) tg.InlineKeyboardButton {
	return tg.InlineKeyboardButton{Text: title, CallbackData: "a:" + cmd}
}
func (a *app) groups(user int64) error {
	rows, e := a.db.Query("select chat_id from groups union select chat_id from known_chats where chat_id<0 and bot_status='administrator' limit 60")
	if e != nil {
		return e
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if e = rows.Scan(&id); e != nil {
			rows.Close()
			return e
		}
		ids = append(ids, id)
	}
	if e = rows.Close(); e != nil {
		return e
	}
	var buttons [][]tg.InlineKeyboardButton
	for _, id := range ids {
		role, e := a.role(id, user)
		if e != nil || role != "manager" && role != "owner" {
			continue
		}
		g, e := a.group(id)
		cmd := "/group "
		if e != nil {
			if role != "owner" {
				continue
			}
			cmd = "/setup "
		}
		title := strings.TrimSpace(g.Label + " " + number(id))
		buttons = append(buttons, []tg.InlineKeyboardButton{shortcut(title, cmd+number(id))})
	}
	if len(buttons) == 0 {
		return a.say(user, a.localized(user, "Start with /setup inside your group.", "請先在群組輸入 /setup。", "请先在群组输入 /setup。"))
	}
	return a.panel(user, a.localized(user, "Choose a group", "選擇群組", "选择群组"), buttons)
}
func (a *app) reviews(user, chat int64) error {
	list, e := a.requests()
	if e != nil {
		return e
	}
	var rows [][]tg.InlineKeyboardButton
	for _, r := range list {
		if r.Chat != chat || r.Phase != "manual_review" {
			continue
		}
		rows = append(rows, []tg.InlineKeyboardButton{shortcut(fmt.Sprintf("✅ %d", r.User), "/review approve "+r.ID), shortcut("🔄", "/review retry "+r.ID), shortcut("❌", "/review decline "+r.ID)})
		if len(rows) >= 20 {
			break
		}
	}
	return a.panel(user, a.localized(user, "Review · approve / retry / decline", "審核 · 批准／重試／拒絕", "审核 · 批准／重试／拒绝")+fmt.Sprintf(" (%d)", len(rows)), rows)
}
