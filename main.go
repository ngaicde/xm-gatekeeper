package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/joho/godotenv"
	tg "github.com/mymmrac/telego"
	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql messages.json web/*
var files embed.FS

type object map[string]any

func encode(v any) string {
	b, e := json.Marshal(v)
	if e != nil {
		panic(e)
	}
	return string(b)
}
func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func token() string {
	b := make([]byte, 16)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
func now() int64            { return time.Now().UnixMilli() }
func number(i int64) string { return strconv.FormatInt(i, 10) }
func env(k, d string) string {
	if s := os.Getenv(k); s != "" {
		return s
	}
	return d
}

type app struct {
	maxActive                      int
	cleanupAt                      int64
	db                             *sql.DB
	bot                            *tg.Bot
	me                             *tg.BotFullInfo
	hook, capURL                   *url.URL
	secret, capSecret, key, assets string
	ctx                            context.Context
	boards                         []board
	labels, messages               map[string]map[string]string
	checks                         chan struct{}
}

func database(path string) (*sql.DB, error) {
	db, e := sql.Open("sqlite", path)
	if e != nil {
		return nil, e
	}
	db.SetMaxOpenConns(1)
	_, e = db.Exec("PRAGMA busy_timeout=3000; PRAGMA foreign_keys=ON; PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL")
	return db, e
}
func schema(db *sql.DB, apply bool) error {
	tx, e := db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if apply {
		if _, e = tx.Exec("CREATE TABLE IF NOT EXISTS schema_migrations(version INTEGER PRIMARY KEY,checksum TEXT NOT NULL, applied_at INTEGER NOT NULL)"); e != nil {
			return e
		}
	}
	var n, maxV int
	if e = tx.QueryRow("select count(*),coalesce(max(version),0) from schema_migrations").Scan(&n, &maxV); e != nil {
		return e
	}
	if n != maxV || n > 4 {
		return errors.New("unexpected schema history")
	}
	for i := 1; i <= 4; i++ {
		b, e := files.ReadFile(fmt.Sprintf("migrations/%d.sql", i))
		if e != nil {
			return e
		}
		if i <= n {
			var hash string
			if tx.QueryRow("select checksum from schema_migrations where version=?", i).Scan(&hash) != nil || hash != digest(b) {
				return fmt.Errorf("migration %d mismatch", i)
			}
			continue
		}
		if !apply {
			return errors.New("run gatekeeper migrate first")
		}
		if _, e = tx.Exec(string(b)); e != nil {
			return e
		}
		if _, e = tx.Exec("insert into schema_migrations values(?,?,?)", i, digest(b), now()); e != nil {
			return e
		}
	}
	return tx.Commit()
}
func main() {
	if e := run(); e != nil {
		log.Fatal(e)
	}
}
func run() error {
	syscall.Umask(0077)
	if e := godotenv.Load(); e != nil && !os.IsNotExist(e) {
		return errors.New("invalid .env")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	a := &app{ctx: ctx, assets: os.Getenv("ASSETS_DIR"), key: os.Getenv("BOT_TOKEN"), secret: os.Getenv("WEBHOOK_SECRET"), capSecret: os.Getenv("CAP_SECRET"), checks: make(chan struct{}, 4)}
	a.maxActive, _ = strconv.Atoi(env("MAX_ACTIVE_SESSIONS", "200"))
	if a.maxActive < 1 || a.maxActive > 2000 {
		return errors.New("invalid MAX_ACTIVE_SESSIONS")
	}
	cmd := "start"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	path := os.Getenv("DATABASE_PATH")
	if !filepath.IsAbs(path) {
		return errors.New("absolute DATABASE_PATH required")
	}
	if cmd != "migrate" {
		if _, e := os.Stat(path); e != nil {
			return e
		}
	}
	db, e := database(path)
	if e != nil {
		return e
	}
	a.db = db
	defer db.Close()
	if cmd == "backup" {
		if len(os.Args) != 3 || !filepath.IsAbs(os.Args[2]) {
			return errors.New("supply absolute backup directory")
		}
		dir := os.Args[2]
		if e = os.MkdirAll(dir, 0700); e != nil {
			return e
		}
		dst := filepath.Join(dir, time.Now().UTC().Format("guard-20060102T150405Z.sqlite"))
		if _, e = db.Exec("VACUUM INTO ?", dst); e != nil {
			return e
		}
		check, e := sql.Open("sqlite", dst)
		if e != nil {
			return e
		}
		defer check.Close()
		var result string
		if check.QueryRow("pragma integrity_check").Scan(&result) != nil || result != "ok" {
			return errors.New("snapshot check failed")
		}
		log.Print(dst)
		return nil
	}
	if cmd == "migrate" || cmd == "start" {
		lock, e := sql.Open("sqlite", path+".lock")
		if e != nil {
			return e
		}
		defer lock.Close()
		if _, e = lock.Exec("PRAGMA locking_mode=EXCLUSIVE; BEGIN EXCLUSIVE"); e != nil {
			return errors.New("bot instance already running")
		}
	}
	if e = schema(db, cmd == "migrate"); e != nil || cmd == "migrate" {
		return e
	}
	if e = a.loadBoards(); e != nil {
		return e
	}
	a.bot, e = tg.NewBot(a.key, tg.WithDiscardLogger(), tg.WithHTTPClient(&http.Client{Timeout: 45 * time.Second}))
	if e != nil {
		return errors.New("invalid bot configuration")
	}
	valid := regexp.MustCompile("^[a-zA-Z0-9_-]{24,256}$")
	if raw := os.Getenv("WEBHOOK_URL"); raw != "" {
		a.hook, e = url.Parse(raw)
		if e != nil || a.hook.Scheme != "https" || a.hook.Host == "" || a.hook.Path == "" || !valid.MatchString(a.secret) {
			return errors.New("invalid webhook configuration")
		}
	}
	if raw := strings.TrimSuffix(os.Getenv("CAP_PUBLIC_URL"), "/"); raw != "" || a.capSecret != "" {
		a.capURL, e = url.Parse(raw)
		if e != nil || a.hook == nil || a.capURL.Scheme != "https" || a.capURL.Host != a.hook.Host || a.capURL.Path == "" || a.capURL.Path == a.hook.Path || len(a.capSecret) < 32 || !valid.MatchString(a.capSecret) || a.capURL.RawQuery != "" || a.capURL.Fragment != "" || a.capURL.User != nil {
			return errors.New("invalid Cap configuration")
		}
		if e = a.capCheck(); e != nil {
			return e
		}
	}
	var busy int
	if e = db.QueryRow("select (select count(*) from outbox where state in ('pending','running'))+(select count(*) from inbox where status='pending' and json_extract(payload_json,'$.Kind') is null)+(select count(*) from join_requests where state in ('pending','challenging','manual_review','approval_pending','decline_pending') and not exists(select 1 from runtime_state where key='go_req:'||join_requests.id))").Scan(&busy); e != nil || busy != 0 {
		return errors.New("drain legacy queues and active requests before switching")
	}
	if cmd == "check" {
		log.Printf("schema and %d boards verified", len(a.boards))
		return nil
	}
	if cmd != "start" {
		return errors.New("unknown command")
	}
	a.me, e = a.bot.GetMe(ctx)
	if e != nil {
		return errors.New("Telegram getMe failed")
	}
	allowed := []string{"message", "edited_message", "chat_join_request", "chat_member", "my_chat_member", "callback_query"}
	failures := make(chan error, 1)
	if a.hook != nil {
		l, e := net.Listen("tcp", "127.0.0.1:"+env("WEBHOOK_PORT", "8788"))
		if e != nil {
			return e
		}
		srv := http.Server{Handler: a, ReadTimeout: 5 * time.Second, WriteTimeout: 35 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16384}
		go func() { failures <- srv.Serve(l) }()
		defer func() {
			c, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			srv.Shutdown(c)
		}()
		if e = a.bot.SetWebhook(ctx, &tg.SetWebhookParams{URL: a.hook.String(), SecretToken: a.secret, AllowedUpdates: allowed, MaxConnections: 20}); e != nil {
			return errors.New("setWebhook failed")
		}
	} else {
		if e = a.bot.DeleteWebhook(ctx, &tg.DeleteWebhookParams{}); e != nil {
			return errors.New("deleteWebhook failed")
		}
		go a.poll(allowed)
	}
	if _, e = db.Exec("insert or replace into runtime_state values('runtime_ready',?)", encode(object{"pid": os.Getpid(), "startedAt": now()})); e != nil {
		return e
	}
	log.Printf("ready @%s", a.me.Username)
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case e := <-failures:
			return e
		case <-tick.C:
			a.tick()
		}
	}
}
