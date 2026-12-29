package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/json"
	"fmt"
	_ "github.com/ncruces/go-sqlite3/driver"
	_ "github.com/ncruces/go-sqlite3/embed"
	"github.com/pelletier/go-toml/v2"
	"go.yaml.in/yaml/v3"
	"golang.org/x/crypto/bcrypt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed web
var assets embed.FS
var db *sql.DB
var mu sync.Mutex

var retry time.Time
var failed int
var site = "site"
var valid = regexp.MustCompile("^[a-zA-Z0-9_-]+[.]md$")
var short = regexp.MustCompile("^/p/([0-9]+)/$")

type Post struct {
	File, Text, Base, Title, URL, Date, Format string
	Tags                                       []string
	Draft, Pending                             bool
}
type Input struct {
	Post
	Password string
}

func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func meta(p *Post) error {
	s := strings.ReplaceAll(p.Text, "\r\n", "\n")
	if len(s) < 8 {
		return fmt.Errorf("缺少文章属性")
	}
	sep := s[:3]
	if (sep != "+++" && sep != "---") || s[3] != '\n' {
		return fmt.Errorf("需要 TOML 或 YAML 头部")
	}
	_, h, ok := strings.Cut(s[3:], "\n"+sep)
	if !ok || (h != "" && !strings.HasPrefix(h, "\n")) {
		return fmt.Errorf("属性分隔符无效")
	}
	raw, _, _ := strings.Cut(s[4:], "\n"+sep)
	var v struct {
		Title string
		URL   string
		Date  any
		Tags  []string
		Draft bool
	}
	var err error
	if sep == "+++" {
		p.Format = "TOML"
		err = toml.Unmarshal([]byte(raw), &v)
	} else {
		p.Format = "YAML"
		err = yaml.Unmarshal([]byte(raw), &v)
	}
	if err != nil || strings.TrimSpace(v.Title) == "" {
		return fmt.Errorf("请检查文章属性和标题")
	}
	p.Title = v.Title
	p.Tags = v.Tags
	p.URL = v.URL
	p.Draft = v.Draft
	p.Date = fmt.Sprint(v.Date)
	if len(p.Date) > 10 {
		p.Date = p.Date[:10]
	}
	return nil
}
func load(file string) (Post, error) {
	p := Post{File: file}
	b, e := os.ReadFile(filepath.Join(site, "content/blog", file))
	if e != nil && !os.IsNotExist(e) {
		return p, e
	}
	p.Text = string(b)
	p.Base = digest(b)
	var base, body string
	err := db.QueryRow("SELECT body,base FROM drafts WHERE file=?", file).Scan(&body, &base)
	if err == nil {
		p.Text = body
		p.Base = base
		p.Pending = true
	} else if err != sql.ErrNoRows {
		return p, err
	} else if e != nil {
		return p, e
	}
	if meta(&p) != nil {
		p.Title = file
	}
	return p, nil
}
func list() ([]Post, error) {
	files, e := os.ReadDir(site + "/content/blog")
	if e != nil {
		return nil, e
	}
	names := map[string]bool{}
	for _, f := range files {
		if f.Type().IsRegular() && valid.MatchString(f.Name()) && f.Name() != "_index.md" {
			names[f.Name()] = true
		}
	}
	rows, e := db.Query("SELECT file FROM drafts")
	if e != nil {
		return nil, e
	}
	for rows.Next() {
		var s string
		if e = rows.Scan(&s); e != nil {
			rows.Close()
			return nil, e
		}
		names[s] = true
	}
	rows.Close()
	out := []Post{}
	for n := range names {
		p, e := load(n)
		if e != nil {
			return nil, e
		}
		out = append(out, p)
	}
	return out, nil
}
func next() (int, error) {
	max := 0
	scan := func(url string) {
		if m := short.FindStringSubmatch(url); m != nil {
			n, _ := strconv.Atoi(m[1])
			if n > max {
				max = n
			}
		}
	}
	e := filepath.WalkDir(site+"/content", func(path string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if !d.Type().IsRegular() || !strings.HasSuffix(path, ".md") {
			return nil
		}
		b, e := os.ReadFile(path)
		if e != nil {
			return e
		}
		p := Post{Text: string(b)}
		if meta(&p) == nil {
			scan(p.URL)
		}
		return nil
	})
	if e != nil {
		return 0, e
	}
	ps, e := list()
	for _, p := range ps {
		scan(p.URL)
	}
	var reserved int
	if e == nil {
		e = db.QueryRow("SELECT coalesce(max(id),0) FROM numbers").Scan(&reserved)
	}
	if reserved > max {
		max = reserved
	}
	return max + 1, e
}
func build(p Post, preview bool) (string, error) {
	dir, e := os.MkdirTemp(".", "stage-")
	if e != nil {
		return "", e
	}
	defer os.RemoveAll(dir)
	if e = os.CopyFS(dir, os.DirFS(site)); e != nil {
		return "", e
	}
	rel := "content/blog/" + p.File
	if e = os.WriteFile(filepath.Join(dir, rel), []byte(p.Text), 0644); e != nil {
		return "", e
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	args := []string{"--gc", "--minify", "--cleanDestinationDir", "--destination", "public"}
	if preview {
		args = append(args, "-D", "-F")
	}
	exe := os.Getenv("HUGO_BINARY")
	if exe == "" {
		exe, _ = filepath.Abs("tools/hugo")
	}
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Dir = dir
	b, e := cmd.CombinedOutput()
	if e != nil {
		log.Print(string(b))
		return "", fmt.Errorf("Hugo 构建失败，请检查文章或构建日志")
	}
	page, e := os.ReadFile(filepath.Join(dir, "public", p.URL, "index.html"))
	if e != nil {
		return "", fmt.Errorf("未生成目标页面，请检查日期、短链和 draft 字段")
	}
	if preview {
		return string(page), nil
	}
	dest := filepath.Join(site, rel)
	old, e := os.ReadFile(dest)
	missing := os.IsNotExist(e)
	if (e != nil && !missing) || digest(old) != p.Base {
		return "", fmt.Errorf("文件已变化")
	}
	if e = os.Rename(filepath.Join(dir, rel), dest); e != nil {
		return "", e
	}
	prev := filepath.Join(dir, "old")
	_, err := os.Stat("public")
	if err == nil {
		e = os.Rename("public", prev)
	} else if !os.IsNotExist(err) {
		e = err
	}
	if e == nil {
		e = os.Rename(filepath.Join(dir, "public"), "public")
		if e != nil && err == nil {
			os.Rename(prev, "public")
		}
	}
	if e != nil {
		if missing {
			os.Remove(dest)
		} else {
			os.WriteFile(dest, old, 0644)
		}
		return "", e
	}
	_, e = db.Exec("DELETE FROM drafts WHERE file=?", p.File)
	return "", e
}
func api(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	reply := func(v any) { json.NewEncoder(w).Encode(v) }
	bad := func(status int, s string) { w.WriteHeader(status); reply(map[string]string{"error": s}) }
	if r.URL.Path == "/api/health" {
		reply(true)
		return
	}
	if r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Origin") != "http://127.0.0.1:55531" || r.Host != "127.0.0.1:55531" {
		bad(403, "仅限本地隧道访问")
		return
	}
	var x Input
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&x) != nil {
		bad(400, "请求无效或超过 2 MiB")
		return
	}
	mu.Lock()
	defer mu.Unlock()
	var hash []byte
	e := db.QueryRow("SELECT hash FROM admin WHERE id=1").Scan(&hash)
	setup := e == sql.ErrNoRows
	if e != nil && !setup {
		bad(500, "数据库错误")
		return
	}
	sessionKey, csrf, err := sessionFor(r)
	if err != nil {
		bad(500, "读取会话失败")
		return
	}
	auth := !setup && csrf != ""
	switch r.URL.Path {
	case "/api/status":
		token := ""
		if auth {
			token = csrf
		}
		var posts []Post
		if auth {
			posts, _ = list()
		}
		reply(map[string]any{"setup": setup, "token": token, "posts": posts})
		return
	case "/api/login":
		if time.Now().Before(retry) {
			bad(429, "请稍后重试")
			return
		}
		if setup {
			if len(x.Password) < 12 || len(x.Password) > 72 {
				bad(400, "密码需要 12–72 字节")
				return
			}
			hash, e = bcrypt.GenerateFromPassword([]byte(x.Password), 12)
			if e == nil {
				_, e = db.Exec("INSERT INTO admin VALUES(1,?)", hash)
			}
			if e != nil {
				bad(500, "初始化失败")
				return
			}
		} else if bcrypt.CompareHashAndPassword(hash, []byte(x.Password)) != nil {
			failed++
			if failed >= 5 {
				retry = time.Now().Add(time.Minute)
				failed = 0
			}
			bad(401, "密码错误")
			return
		}
		failed = 0
		csrf, e = loginSession(w, sessionKey)
		if e != nil {
			bad(500, "登录会话保存失败")
			return
		}
		reply(map[string]string{"token": csrf})
		return
	}
	if !auth || r.Header.Get("X-CSRF") != csrf {
		bad(401, "请重新登录")
		return
	}
	switch r.URL.Path {
	case "/api/logout":
		if _, err := db.Exec("DELETE FROM wish_sessions WHERE token_hash=?", sessionKey); err != nil {
			bad(500, "退出失败")
			return
		}
		sendSession(w, "", time.Unix(1, 0), -1)
		reply(true)
	case "/api/list":
		ps, e := list()
		if e != nil {
			bad(500, "读取失败")
			return
		}
		reply(ps)
	case "/api/history":
		rows, e := db.Query("SELECT msg FROM history ORDER BY rowid DESC LIMIT 30")
		if e != nil {
			bad(500, "读取失败")
			return
		}
		defer rows.Close()
		h := []string{}
		for rows.Next() {
			var s string
			rows.Scan(&s)
			h = append(h, s)
		}
		reply(h)
	case "/api/new":
		n, e := next()
		if e != nil {
			bad(500, "短链分配失败")
			return
		}
		f := "post-" + rand.Text() + ".md"
		s := fmt.Sprintf("+++\ntitle = \"未命名文章\"\ndate = \"%s\"\nurl = \"/p/%d/\"\ntags = []\ndraft = false\n+++\n\n", time.Now().UTC().Format(time.RFC3339), n)
		tx, e := db.Begin()
		if e == nil {
			defer tx.Rollback()
			_, e = tx.Exec("INSERT INTO numbers VALUES(?)", n)
			if e == nil {
				_, e = tx.Exec("INSERT INTO drafts VALUES(?,?,?)", f, s, digest(nil))
			}
			if e == nil {
				e = tx.Commit()
			}
		}
		if e != nil {
			bad(500, "新建失败")
			return
		}
		p, _ := load(f)
		reply(p)
	case "/api/save", "/api/preview", "/api/publish":
		if !valid.MatchString(x.File) || x.File == "_index.md" {
			bad(400, "路径无效")
			return
		}
		p, e := load(x.File)
		if e != nil {
			bad(404, "文章不存在")
			return
		}
		b, e := os.ReadFile(filepath.Join(site, "content/blog", x.File))
		if (e != nil && !os.IsNotExist(e)) || digest(b) != x.Base || p.Base != x.Base || r.Header.Get("X-Revision") != digest([]byte(p.Text)) {
			bad(409, "内容已变化，请复制当前内容后重新加载")
			return
		}
		p.Text = x.Text
		if r.URL.Path == "/api/save" {
			_, e = db.Exec("INSERT OR REPLACE INTO drafts VALUES(?,?,?)", p.File, p.Text, p.Base)
			if e != nil {
				bad(500, "暂存失败")
				return
			}
			p, _ = load(p.File)
			reply(p)
			return
		}
		if meta(&p) != nil || !short.MatchString(p.URL) {
			bad(400, "请检查标题、属性和 /p/数字/ 短链")
			return
		}
		ps, e := list()
		if e != nil {
			bad(500, "读取失败")
			return
		}
		for _, q := range ps {
			if q.File != p.File && q.URL == p.URL {
				bad(409, "短链已占用")
				return
			}
		}
		preview := r.URL.Path == "/api/preview"
		if !preview && p.Draft {
			bad(400, "发布前请把 draft 改为 false")
			return
		}
		page, e := build(p, preview)
		if !preview {
			result := "已发布"
			if e != nil {
				result = e.Error()
			}
			db.Exec("INSERT INTO history VALUES(?)", time.Now().Format("2006-01-02 15:04")+" · "+p.Title+" · "+result)
		}
		if e != nil {
			bad(422, e.Error())
			return
		}
		if preview {
			reply(page)
		} else {
			p, _ = load(p.File)
			reply(p)
		}
	default:
		bad(404, "无此接口")
	}
}
func main() {
	bind := "127.0.0.1"
	if os.Getenv("WISH_BIND") == "0.0.0.0" {
		bind = "0.0.0.0"
	}
	port := "55530"
	if os.Getenv("WISH_SMOKE") == "1" {
		port = "55532"
	}
	var e error
	db, e = sql.Open("sqlite3", "file:data/wish.db")
	if e != nil {
		log.Fatal(e)
	}
	db.SetMaxOpenConns(1)
	for _, s := range []string{"CREATE TABLE IF NOT EXISTS admin(id INTEGER PRIMARY KEY,hash BLOB)", "CREATE TABLE IF NOT EXISTS drafts(file TEXT PRIMARY KEY,body TEXT,base TEXT)", "CREATE TABLE IF NOT EXISTS numbers(id INTEGER PRIMARY KEY)", "CREATE TABLE IF NOT EXISTS history(msg TEXT)"} {
		if _, e = db.Exec(s); e != nil {
			log.Fatal(e)
		}
	}
	initSessions()
	staticHandler(http.DefaultServeMux)
	http.HandleFunc("/api/", api)
	srv := http.Server{Addr: bind + ":" + port, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 45 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		http.DefaultServeMux.ServeHTTP(w, r)
	})}
	log.Fatal(srv.ListenAndServe())
}

