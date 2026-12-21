package main

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	tg "github.com/mymmrac/telego"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func fixture(t *testing.T) *app {
	t.Helper()
	db, e := database(t.TempDir() + "/guard.sqlite")
	must(t, e)
	t.Cleanup(func() { db.Close() })
	must(t, schema(db, true))
	must(t, schema(db, false))
	_, e = db.Exec("insert into groups(chat_id,owner_user_id,enabled,settings_json,owner_checked_at,updated_at) values(-100123,7,1,?,0,0)", encode(defaults()))
	must(t, e)
	a := &app{maxActive: 200, db: db, ctx: t.Context(), key: "123456789:01234567890123456789012345678901234", secret: "secret", assets: "assets", hook: &url.URL{Path: "/tg"}, me: &tg.BotFullInfo{ID: 123456789, Username: "testbot"}, capSecret: token() + token(), checks: make(chan struct{}, 4)}
	must(t, a.loadBoards())
	return a
}
func post(a *app, path, body, secret string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", path, strings.NewReader(body))
	r.Header.Set("X-Telegram-Bot-Api-Secret-Token", secret)
	r.Header.Set("Origin", "https://example.org")
	r.Header.Set("Authorization", "Bearer "+secret)
	a.ServeHTTP(w, r)
	return w
}
func TestDurableWebhook(t *testing.T) {
	a := fixture(t)
	for _, v := range []struct {
		body, key string
		code      int
	}{{"{}", "", 403}, {"{}", "secret", 400}, {strings.Repeat("x", 1<<20+1), "secret", 413}} {
		if w := post(a, "/tg", v.body, v.key); w.Code != v.code {
			t.Fatal(w.Code)
		}
	}
	body := `{"update_id":42,"chat_join_request":{"chat":{"id":-100123},"from":{"id":8,"first_name":"PRIVATE"},"bio":"PRIVATE","date":123,"user_chat_id":8}}`
	for range 2 {
		if w := post(a, "/tg", body, "secret"); w.Code != 200 {
			t.Fatal(w.Code)
		}
	}
	var n int
	var raw string
	must(t, a.db.QueryRow("select count(*),payload_json from inbox").Scan(&n, &raw))
	if n != 1 || strings.Contains(raw, "PRIVATE") {
		t.Fatal(n, raw)
	}
	a.db.Close()
	if post(a, "/tg", body, "secret").Code != 500 {
		t.Fatal("ack before commit")
	}
}
func TestProjection(t *testing.T) {
	a := fixture(t)
	_, e := a.db.Exec("insert into runtime_state values('risk_keyword:-100123:spam','1')")
	must(t, e)
	u := tg.Update{UpdateID: 7, EditedMessage: &tg.Message{Chat: tg.Chat{ID: -100123}, From: &tg.User{ID: 10}, Text: "secret s.p a m"}}
	v, e := a.project(u)
	must(t, e)
	if v.Kind != "risk" || strings.Contains(encode(v), "secret") {
		t.Fatal(v)
	}
	must(t, a.accept([]tg.Update{u}, true))
	var n int
	must(t, a.db.QueryRow("select value from runtime_state where key='poll_offset'").Scan(&n))
	if n != 8 {
		t.Fatal(n)
	}
}
func TestSchemaDrift(t *testing.T) {
	a := fixture(t)
	_, e := a.db.Exec("update schema_migrations set checksum='bad'")
	must(t, e)
	if schema(a.db, true) == nil {
		t.Fatal("accepted drift")
	}
}
func only(t *testing.T, a *app) request {
	t.Helper()
	rs, e := a.requests()
	must(t, e)
	if len(rs) != 1 {
		t.Fatalf("requests: %v", rs)
	}
	return rs[0]
}
func join(t *testing.T, a *app, kind string) {
	contact := int64(8)
	if kind == "member" {
		contact = -100123
	}
	must(t, a.join(event{ID: 1, Chat: -100123, Contact: contact, User: 8, Date: now(), Kind: kind}))
}
func TestFailSafe(t *testing.T) {
	a := fixture(t)
	join(t, a, "request")
	r := only(t, a)
	r.Deadline = now() - 1
	a.issue()
	must(t, a.save(r, "answer"))
	must(t, a.advance(only(t, a)))
	if only(t, a).Phase != "manual_review" {
		t.Fatal("unsafe timeout")
	}
}
func TestCap(t *testing.T) {
	a := fixture(t)
	a.capURL, _ = url.Parse("https://example.org/guard")
	join(t, a, "request")
	r := only(t, a)
	must(t, a.save(r, "cap"))
	sign := func(id int64, age int64) string {
		p := url.Values{"auth_date": {number(time.Now().Unix() - age)}, "start_param": {"cap_" + r.ID}, "user": {encode(object{"id": id})}}
		p.Set("hash", hex.EncodeToString(mac(mac([]byte("WebAppData"), a.key), "auth_date="+p.Get("auth_date")+"\nstart_param="+p.Get("start_param")+"\nuser="+p.Get("user"))))
		return p.Encode()
	}
	for _, init := range []string{sign(8, 601), sign(9, 0), sign(8, 0) + "&user=x"} {
		if post(a, "/guard/session", encode(object{"initData": init, "requestId": r.ID}), "").Code != 403 {
			t.Fatal("invalid identity")
		}
	}
	body := object{"initData": sign(8, 0), "requestId": r.ID, "locale": "zh-TW"}
	var result object
	session := func() object {
		w := post(a, "/guard/session", encode(body), "")
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
		var out object
		must(t, json.Unmarshal(w.Body.Bytes(), &out))
		return out
	}
	result = session()
	if result["needsFactionAnswer"] != true {
		t.Fatal(result)
	}
	body["factionName"] = " " + strings.ToLower(result["displayName"].(string))
	ticket := session()["ticket"].(string)
	if post(a, "/guard/api/challenge", "{}", "wrong").Code != 403 {
		t.Fatal("bad ticket")
	}
	if w := post(a, "/guard/api/challenge", "{}", ticket); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if w := post(a, "/guard/api/redeem", `{"token":"invalid","solutions":[]}`, ticket); w.Code == 200 {
		t.Fatal("accepted invalid redemption")
	}
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestMemberFlow(t *testing.T) {
	a := fixture(t)
	var codes []string
	var methods []string
	client := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		method := strings.Split(r.URL.Path, "/")[2]
		methods = append(methods, method)
		result := "true"
		if method == "sendPhoto" {
			must(t, r.ParseMultipartForm(2<<20))
			var keys tg.InlineKeyboardMarkup
			must(t, json.Unmarshal([]byte(r.FormValue("reply_markup")), &keys))
			codes = nil
			for _, row := range keys.InlineKeyboard {
				for _, b := range row {
					codes = append(codes, b.CallbackData)
				}
			}
			result = fmt.Sprintf(`{"message_id":%d,"date":123,"chat":{"id":-100123,"type":"supergroup"}}`, len(methods))
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":` + result + "}"))}, nil
	})}
	var e error
	a.bot, e = tg.NewBot(a.key, tg.WithHTTPClient(client), tg.WithDiscardLogger())
	must(t, e)
	join(t, a, "member")
	a.tick()
	for round := 1; round <= 2; round++ {
		a.tick()
		r := only(t, a)
		if r.Phase != "answer" || r.Round != round {
			t.Fatal(r.Phase, r.Round, methods)
		}
		v := event{Chat: r.Contact, User: 99, Message: r.Photo}
		for _, c := range codes {
			if digest([]byte(c)) == r.Answer {
				v.Data = c
			}
		}
		if v.Data == "" {
			t.Fatal("missing answer")
		}
		must(t, a.answer(v))
		if only(t, a).Phase != "answer" {
			t.Fatal("wrong user accepted")
		}
		v.User = 8
		must(t, a.answer(v))
		must(t, a.answer(v))
	}
	if only(t, a).Phase != "approve" {
		t.Fatal(methods)
	}
	a.tick()
	var state string
	must(t, a.db.QueryRow("select state from join_requests").Scan(&state))
	if state != "approved" || methods[0] != "restrictChatMember" || methods[len(methods)-1] != "restrictChatMember" {
		t.Fatal(methods, state)
	}
}

func TestRaidAndCapacity(t *testing.T) {
	for _, raid := range []bool{true, false} {
		a := fixture(t)
		if raid {
			_, e := a.db.Exec("update groups set raid_mode=1")
			must(t, e)
		} else {
			a.maxActive = 0
		}
		join(t, a, "member")
		if only(t, a).Phase != "hold" {
			t.Fatal("member must be muted before review")
		}
	}
}
func TestBoundCallbacks(t *testing.T) {
	for _, v := range []event{{Chat: 7, User: 8, Message: 4}, {Chat: 8, User: 9, Message: 4}, {Chat: 8, User: 8, Message: 5}} {
		a := fixture(t)
		join(t, a, "request")
		r := only(t, a)
		v.Data = "c:" + token()
		r.Answer = digest([]byte(v.Data))
		r.Options = []string{r.Answer}
		r.Photo = 4
		must(t, a.save(r, "answer"))
		must(t, a.answer(v))
		if only(t, a).Phase != "answer" {
			t.Fatal("cross-session answer")
		}
	}
}
func TestAdmitted(t *testing.T) {
	a := fixture(t)
	var update tg.Update
	must(t, json.Unmarshal([]byte(`{"update_id":4,"chat_member":{"from":{"id":7},"chat":{"id":-100123},"old_chat_member":{"status":"left","user":{"id":8}},"new_chat_member":{"status":"member","user":{"id":8}}}}`), &update))
	v, e := a.project(update)
	must(t, e)
	if v.Kind != "admitted" {
		t.Fatal(v)
	}
	update.ChatMember.From.ID = 8
	v, e = a.project(update)
	must(t, e)
	if v.Kind != "member" {
		t.Fatal(v)
	}
}
func TestSettings(t *testing.T) {
	g := group{settings: defaults()}
	if g.set("attempts", "0") || g.set("quarantine", "invalid") || !g.set("attempts", "3") || g.Attempts != 3 {
		t.Fatal(g)
	}
}
