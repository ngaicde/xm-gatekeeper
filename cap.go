package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"
)

var capFiles = map[string]string{
	"/widget.js": "node_modules/cap-widget/cap.min.js", "/hashwx.wasm": "node_modules/@cap.js/wasm/browser/hashwx.wasm", "/pako.js": "node_modules/pako/dist/pako_inflate.min.js",
	"/emblem-0.png": "apps/bot/src/cap/emblem-0.png", "/emblem-1.png": "apps/bot/src/cap/emblem-1.png",
}

// The vendor's JS SDK implements HashWX and browser instrumentation. Only pass
// the challenge parameters through stdin. No bot token or inherited environment.
const sdk = `import {generateChallenge,validateChallenge} from 'capjs-core';
import {readFileSync} from 'node:fs';
const {secret,scope,body,expiresMs}=JSON.parse(readFileSync(0,'utf8'));
const result=body?await validateChallenge(secret,body,{scope}):
await generateChallenge(secret,{scope,expiresMs,format:2,protocols:['hashwx','instrumentation'],instrumentation:{blockAutomatedBrowsers:true,obfuscationLevel:3}});
process.stdout.write(JSON.stringify(result));`

func (a *app) engine(ticket string, body object, ttl int64) (object, error) {
	ctx, stop := context.WithTimeout(a.ctx, 18*time.Second)
	defer stop()
	c := exec.CommandContext(ctx, "node", "--input-type=module", "-e", sdk)
	c.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin"}
	c.Stdin = strings.NewReader(encode(object{"scope": ticket, "body": body, "secret": a.capSecret, "expiresMs": ttl}))
	raw, e := c.Output()
	if e != nil {
		return nil, e
	}
	var out object
	e = json.Unmarshal(raw, &out)
	return out, e
}
func (a *app) capCheck() error {
	for _, path := range capFiles {
		if _, e := os.Stat(path); e != nil {
			return e
		}
	}
	out, e := a.engine(token(), nil, 60000)
	if e != nil || out["token"] == nil {
		return errors.New("Cap SDK preflight failed")
	}
	return nil
}
func mac(key []byte, s string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(s))
	return h.Sum(nil)
}
func (a *app) identity(data, id string) int64 {
	if len(data) > 16384 {
		return 0
	}
	p, e := url.ParseQuery(data)
	if e != nil {
		return 0
	}
	var pairs []string
	for k, v := range p {
		if len(v) != 1 {
			return 0
		}
		if k != "hash" {
			pairs = append(pairs, k+"="+v[0])
		}
	}
	sort.Strings(pairs)
	hash, e := hex.DecodeString(p.Get("hash"))
	if e != nil || !hmac.Equal(hash, mac(mac([]byte("WebAppData"), a.key), strings.Join(pairs, "\n"))) {
		return 0
	}
	t, e := strconv.ParseInt(p.Get("auth_date"), 10, 64)
	n := time.Now().Unix()
	if e != nil || t < n-600 || t > n+30 || p.Get("start_param") != "" && p.Get("start_param") != "cap_"+id {
		return 0
	}
	var u struct{ ID int64 }
	if json.Unmarshal([]byte(p.Get("user")), &u) != nil || u.ID <= 0 {
		return 0
	}
	return u.ID
}
func (a *app) cap(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, a.capURL.Path)
	if r.Method == "GET" {
		if path == "" {
			b, _ := files.ReadFile("web/index.html")
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write(bytes.ReplaceAll(b, []byte("__CAP_BASE__"), []byte(a.capURL.EscapedPath())))
			return
		}
		if file := capFiles[path]; file != "" {
			http.ServeFile(w, r, file)
			return
		}
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	reply := func(code int, out object) { w.WriteHeader(code); json.NewEncoder(w).Encode(out) }
	fail := func(code int) { reply(code, object{"success": false}) }
	if r.Method != "POST" || r.Header.Get("Origin") != "https://"+a.capURL.Host {
		fail(403)
		return
	}
	raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 131072))
	if e != nil {
		fail(413)
		return
	}
	var body object
	if json.Unmarshal(raw, &body) != nil || body == nil {
		fail(400)
		return
	}
	if path == "/api/challenge" || path == "/api/redeem" {
		ticket := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		hash := digest([]byte(ticket))
		var id string
		var deadline int64
		if len(ticket) != 22 || a.db.QueryRow(`select c.request_id,min(c.expires_at,j.deadline_at) from cap_sessions c join join_requests j on c.request_id=j.id where c.ticket_hash=? and c.passed_at is null and j.state='pending'`, hash).Scan(&id, &deadline) != nil || deadline <= now() {
			fail(403)
			return
		}
		select {
		case a.checks <- struct{}{}:
			defer func() { <-a.checks }()
		default:
			a.issue()
			fail(429)
			return
		}
		if path == "/api/challenge" {
			res, e := a.db.Exec("update cap_sessions set last_challenge_at=?,challenge_count=challenge_count+1 where ticket_hash=? and last_challenge_at<? and challenge_count<8", now(), hash, now()-1000)
			if e != nil {
				fail(500)
				return
			}
			if n, _ := res.RowsAffected(); n != 1 {
				a.issue()
				fail(429)
				return
			}
			out, e := a.engine(ticket, nil, min(240000, deadline-now()))
			if e != nil {
				a.issue()
				fail(503)
				return
			}
			reply(200, out)
			return
		}
		if _, ok := body["solutions"].([]any); !ok {
			fail(400)
			return
		}
		if _, ok := body["token"].(string); !ok {
			fail(400)
			return
		}
		out, e := a.engine(ticket, body, 0)
		if e != nil {
			a.issue()
			fail(503)
			return
		}
		if out["success"] != true {
			fail(400)
			return
		}
		res, e := a.db.Exec(`update cap_sessions set passed_at=? where ticket_hash=? and passed_at is null and expires_at>? and exists(select 1 from join_requests where id=? and state='pending' and deadline_at>?)`, now(), hash, now(), id, now())
		if e != nil {
			fail(500)
			return
		}
		if n, _ := res.RowsAffected(); n != 1 {
			fail(409)
			return
		}
		reply(200, object{"success": true, "token": out["token"], "expires": out["expires"], "state": "waiting"})
		return
	}
	if path != "/session" && path != "/language" && path != "/status" {
		fail(404)
		return
	}
	id, _ := body["requestId"].(string)
	init, _ := body["initData"].(string)
	uid := a.identity(init, id)
	var state string
	var deadline int64
	if uid == 0 || a.db.QueryRow("select state,deadline_at from join_requests where id=? and user_id=?", id, uid).Scan(&state, &deadline) != nil {
		fail(403)
		return
	}
	var val string
	var req request
	if a.db.QueryRow("select value from runtime_state where key=?", "go_req:"+id).Scan(&val) == nil {
		json.Unmarshal([]byte(val), &req)
	}
	if path == "/status" {
		out := object{"state": "review"}
		switch state {
		case "declined", "decline_pending":
			out["state"] = "removed"
		case "approved", "approval_pending":
			out["state"] = "finished"
		case "pending", "challenging":
			out["state"] = "waiting"
			if req.Phase == "answer" && req.Photo > 0 {
				out["state"] = "ready"
				if req.Chat == req.Contact && strings.HasPrefix(number(req.Chat), "-100") {
					out["returnUrl"] = "https://t.me/c/" + number(req.Chat)[4:] + "/" + strconv.Itoa(req.Photo)
				}
			}
		}
		reply(200, out)
		return
	}
	if deadline <= now() || req.User != uid || req.Phase != "cap" && req.Phase != "answer" && req.Phase != "photo" {
		fail(403)
		return
	}
	locale, _ := body["locale"].(string)
	var saved string
	a.db.QueryRow("select locale from user_preferences where user_id=?", uid).Scan(&saved)
	if path != "/language" && saved != "" && body["explicitLanguage"] != true {
		locale = saved
	}
	if a.messages[locale] != nil {
		_, e = a.db.Exec("insert into user_preferences(user_id,locale,last_seen_at) values(?,?,?) on conflict(user_id) do update set locale=excluded.locale,last_seen_at=excluded.last_seen_at", uid, locale, now())
		if e != nil {
			fail(500)
			return
		}
	} else if path == "/language" {
		fail(400)
		return
	} else {
		locale = req.Locale
	}
	if path == "/language" {
		reply(200, object{"success": true})
		return
	}
	var passed int64
	if a.db.QueryRow("select passed_at from cap_sessions where request_id=?", id).Scan(&passed) == nil && passed > 0 {
		reply(200, object{"passed": true, "locale": locale})
		return
	}
	draw := int(mac([]byte(a.capSecret), "faction:"+id)[0] % 2)
	expected := []string{"Resistance", "Enlightened"}[draw]
	name, _ := body["factionName"].(string)
	if !strings.EqualFold(strings.TrimSpace(name), expected) {
		reply(200, object{"needsFactionAnswer": true, "displayName": expected, "emblem": "emblem-" + strconv.Itoa(draw) + ".png", "locale": locale})
		return
	}
	ticket := token()
	res, e := a.db.Exec("insert into cap_sessions(request_id,ticket_hash,expires_at) values(?,?,?) on conflict(request_id) do update set ticket_hash=excluded.ticket_hash where passed_at is null", id, digest([]byte(ticket)), deadline)
	if e != nil {
		fail(500)
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		fail(409)
		return
	}
	reply(200, object{"ticket": ticket})
}
func (a *app) issue() {
	a.db.Exec("insert or replace into runtime_state values('verification_service_issue_at',?)", number(now()))
}
