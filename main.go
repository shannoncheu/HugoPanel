package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"embed"
	"encoding/json"
	"fmt"
	_ "github.com/ncruces/go-sqlite3/driver"
	_ "github.com/ncruces/go-sqlite3/embed"
	"github.com/pelletier/go-toml/v2"
	"go.yaml.in/yaml/v3"
	"golang.org/x/crypto/bcrypt"
	"io"
	"io/fs"
	"log"
	"math"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

//go:embed web
var assets embed.FS
var db *sql.DB
var mu sync.Mutex
var loginSem = make(chan struct{}, 2)
var previewSem = make(chan struct{}, 2)
var gzipPool = sync.Pool{
	New: func() any {
		w, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
		return w
	},
}

var retry time.Time
var failed int
var valid = regexp.MustCompile("^[a-zA-Z0-9_-]+[.]md$")
var short = regexp.MustCompile("^/p/([0-9]{1,15})/$")

type Post struct {
	File, Text, Base, Title, URL, Date, RawDate, Format string
	Tags                                                []string
	Draft, Pending, Conflict, BadMeta                   bool
}
type Input struct {
	Post
	Password string
	Tag      string
	NewTag   string
	Release  string
}

func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

func splitFrontmatter(text string) (sep, raw string, ok bool) {
	s := strings.TrimPrefix(text, "\xef\xbb\xbf")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	if len(s) < 7 {
		return "", "", false
	}
	sep = s[:3]
	if (sep != "+++" && sep != "---") || s[3] != '\n' {
		return "", "", false
	}
	rest := s[4:]
	if rest == sep || strings.HasPrefix(rest, sep+"\n") {
		return sep, "", true
	}
	offset := 0
	for {
		idx := strings.Index(rest[offset:], "\n"+sep)
		if idx < 0 {
			return "", "", false
		}
		pos := offset + idx
		after := pos + 1 + len(sep)
		if after == len(rest) || rest[after] == '\n' {
			return sep, rest[:pos], true
		}
		offset = after
	}
}

func meta(p *Post) error {
	sep, raw, ok := splitFrontmatter(p.Text)
	if !ok {
		return fmt.Errorf("需要有效的 TOML 或 YAML 头部")
	}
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
		if strings.TrimSpace(raw) != "" {
			var doc yaml.Node
			err = yaml.Unmarshal([]byte(raw), &doc)
			if err == nil && doc.Kind == yaml.DocumentNode && len(doc.Content) == 1 && doc.Content[0].Kind == yaml.MappingNode {
				m := doc.Content[0]
				for i := 0; i+1 < len(m.Content); i += 2 {
					if m.Content[i].Kind == yaml.ScalarNode {
						low := strings.ToLower(m.Content[i].Value)
						switch low {
						case "title", "url", "date", "tags", "draft":
							m.Content[i].Value = low
						}
					}
				}
				err = m.Decode(&v)
			} else if err == nil && doc.Kind != 0 && len(doc.Content) > 0 && doc.Content[0].Kind != yaml.MappingNode {
				err = fmt.Errorf("属性必须为映射对象")
			}
		}
	}
	if err != nil || strings.TrimSpace(v.Title) == "" {
		return fmt.Errorf("请检查文章属性和标题")
	}
	p.Title = v.Title
	p.Tags = v.Tags
	p.URL = v.URL
	p.Draft = v.Draft
	p.Date = ""
	p.RawDate = ""
	if v.Date != nil {
		switch d := v.Date.(type) {
		case time.Time:
			p.RawDate = d.UTC().Format(time.RFC3339)
			p.Date = d.Format("2006-01-02")
		default:
			s := strings.TrimSpace(fmt.Sprint(v.Date))
			if t, parseErr := time.Parse(time.RFC3339, s); parseErr == nil {
				p.RawDate = t.UTC().Format(time.RFC3339)
			} else {
				p.RawDate = s
			}
			runes := []rune(s)
			if len(runes) > 10 {
				p.Date = string(runes[:10])
			} else {
				p.Date = s
			}
		}
	}
	return nil
}

type cachedMD struct {
	text      string
	digest    string
	title     string
	url       string
	date      string
	rawDate   string
	format    string
	tags      []string
	draft     bool
	badMeta   bool
	size      int64
	modTime   time.Time
	ino       uint64
	ctimeSec  int64
	ctimeNsec int64
}

const mdCacheMax = 4096

var (
	mdCacheMu sync.RWMutex
	mdCache   = map[string]cachedMD{}
)

func clearMDCache() {
	mdCacheMu.Lock()
	mdCache = map[string]cachedMD{}
	mdCacheMu.Unlock()
}

func invalidateMDCache(path string) {
	clean := filepath.Clean(path)
	mdCacheMu.Lock()
	delete(mdCache, clean)
	mdCacheMu.Unlock()
}

func cloneCachedMD(c cachedMD) cachedMD {
	if c.tags != nil {
		c.tags = append([]string(nil), c.tags...)
	}
	return c
}

func statIdentity(info os.FileInfo) (ino uint64, ctimeSec, ctimeNsec int64, ok bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, 0, false
	}
	return st.Ino, int64(st.Ctim.Sec), int64(st.Ctim.Nsec), true
}

func readCachedMD(path string) (cachedMD, error) {
	clean := filepath.Clean(path)
	info, err := os.Stat(clean)
	if err != nil {
		invalidateMDCache(clean)
		return cachedMD{}, err
	}
	size := info.Size()
	modTime := info.ModTime()
	ino, csec, cnsec, hasStat := statIdentity(info)

	if hasStat {
		mdCacheMu.RLock()
		entry, ok := mdCache[clean]
		mdCacheMu.RUnlock()
		if ok && entry.size == size && entry.modTime.Equal(modTime) && entry.ino == ino && entry.ctimeSec == csec && entry.ctimeNsec == cnsec {
			return cloneCachedMD(entry), nil
		}
	}

	b, err := os.ReadFile(clean)
	if err != nil {
		invalidateMDCache(clean)
		return cachedMD{}, err
	}
	tmp := Post{Text: string(b)}
	badMeta := meta(&tmp) != nil
	entry := cachedMD{
		text:      tmp.Text,
		digest:    digest(b),
		title:     tmp.Title,
		url:       tmp.URL,
		date:      tmp.Date,
		rawDate:   tmp.RawDate,
		format:    tmp.Format,
		tags:      append([]string(nil), tmp.Tags...),
		draft:     tmp.Draft,
		badMeta:   badMeta,
		size:      size,
		modTime:   modTime,
		ino:       ino,
		ctimeSec:  csec,
		ctimeNsec: cnsec,
	}
	if hasStat {
		mdCacheMu.Lock()
		if len(mdCache) >= mdCacheMax {
			mdCache = map[string]cachedMD{}
		}
		mdCache[clean] = entry
		mdCacheMu.Unlock()
	}
	return cloneCachedMD(entry), nil
}

type draftRow struct {
	body string
	base string
}

func configureDB(d *sql.DB) error {
	d.SetMaxOpenConns(1)
	for _, p := range []string{
		"PRAGMA journal_mode=WAL",
		"PRAGMA synchronous=NORMAL",
		"PRAGMA busy_timeout=5000",
	} {
		if _, err := d.Exec(p); err != nil {
			return err
		}
	}
	return nil
}

func recordHistory(execer interface {
	Exec(string, ...any) (sql.Result, error)
}, msg string) error {
	if _, err := execer.Exec("INSERT INTO history VALUES(?)", msg); err != nil {
		return err
	}
	if _, err := execer.Exec("DELETE FROM history WHERE rowid NOT IN (SELECT rowid FROM history ORDER BY rowid DESC LIMIT 200)"); err != nil {
		log.Printf("history prune failed: %v", err)
	}
	return nil
}

func loadDraftMap() (map[string]draftRow, error) {
	rows, err := db.Query("SELECT file, body, base FROM drafts")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	dm := map[string]draftRow{}
	for rows.Next() {
		var file, body, base string
		if err := rows.Scan(&file, &body, &base); err != nil {
			return nil, err
		}
		if valid.MatchString(file) && file != "_index.md" {
			dm[file] = draftRow{body: body, base: base}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return dm, nil
}

func loadWithDraft(siteReal, blogReal, file string, dm map[string]draftRow) (Post, error) {
	p := Post{File: file}
	if !valid.MatchString(file) || file == "_index.md" {
		return p, fmt.Errorf("路径无效")
	}
	target := filepath.Join(blogReal, file)
	if linfo, err := os.Lstat(target); err == nil {
		if linfo.Mode()&os.ModeSymlink != 0 {
			resolved, err := resolveSymlinkTarget(target)
			if err != nil || !isSubpath(siteReal, resolved) {
				return p, fmt.Errorf("检测到符号链接逃逸")
			}
		}
	} else if !os.IsNotExist(err) {
		return p, err
	}
	if !isSubpath(blogReal, target) {
		return p, fmt.Errorf("路径越界")
	}
	cached, readErr := readCachedMD(target)
	if readErr != nil && !os.IsNotExist(readErr) {
		return p, readErr
	}
	diskBase := digest(nil)
	if readErr == nil {
		diskBase = cached.digest
	}
	if dr, ok := dm[file]; ok {
		p.Text = dr.body
		p.Base = dr.base
		p.Pending = true
		p.Conflict = dr.base != diskBase
		if meta(&p) != nil {
			p.Title = file
			p.BadMeta = true
		}
		return p, nil
	}
	if readErr != nil {
		return p, readErr
	}
	p.Text = cached.text
	p.Base = diskBase
	p.Title = cached.title
	p.URL = cached.url
	p.Date = cached.date
	p.RawDate = cached.rawDate
	p.Format = cached.format
	p.Tags = cached.tags
	p.Draft = cached.draft
	p.BadMeta = cached.badMeta
	if p.BadMeta {
		p.Title = file
	}
	return p, nil
}

func load(file string) (Post, error) {
	p := Post{File: file}
	blogPath, e := safeBlogPath(cfg.SiteDir, file)
	if e != nil {
		return p, e
	}
	b, e := os.ReadFile(blogPath)
	if e != nil && !os.IsNotExist(e) {
		return p, e
	}
	diskBase := digest(b)
	p.Text = string(b)
	p.Base = diskBase
	var base, body string
	err := db.QueryRow("SELECT body,base FROM drafts WHERE file=?", file).Scan(&body, &base)
	if err == nil {
		p.Text = body
		p.Base = base
		p.Pending = true
		p.Conflict = base != diskBase
	} else if err != sql.ErrNoRows {
		return p, err
	} else if e != nil {
		return p, e
	}
	if meta(&p) != nil {
		p.Title = file
		p.BadMeta = true
	}
	return p, nil
}

func list() ([]Post, error) {
	siteReal, e := filepath.EvalSymlinks(cfg.SiteDir)
	if e != nil {
		return nil, e
	}
	siteReal = filepath.Clean(siteReal)
	blogReal, e := validatePathWithinBase(siteReal, filepath.Join(siteReal, "content", "blog"), true, true)
	if e != nil {
		return nil, e
	}
	files, e := os.ReadDir(blogReal)
	if e != nil {
		return nil, e
	}
	names := map[string]bool{}
	for _, f := range files {
		if f.Type().IsRegular() && valid.MatchString(f.Name()) && f.Name() != "_index.md" {
			names[f.Name()] = true
		}
	}
	dm, e := loadDraftMap()
	if e != nil {
		return nil, e
	}
	for s := range dm {
		names[s] = true
	}
	out := make([]Post, 0, len(names))
	for n := range names {
		p, e := loadWithDraft(siteReal, blogReal, n, dm)
		if e != nil {
			return nil, e
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		di, dj := out[i].RawDate, out[j].RawDate
		if di == "" {
			di = out[i].Date
		}
		if dj == "" {
			dj = out[j].Date
		}
		if di != dj {
			return di > dj
		}
		return out[i].File < out[j].File
	})
	return out, nil
}

func next() (int, error) {
	max := 0
	scan := func(url string) {
		if m := short.FindStringSubmatch(url); m != nil {
			n, err := strconv.Atoi(m[1])
			if err == nil && n > max {
				max = n
			}
		}
	}
	contentDir := filepath.Join(cfg.SiteDir, "content")
	e := filepath.WalkDir(contentDir, func(path string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if !d.Type().IsRegular() || !strings.HasSuffix(path, ".md") {
			return nil
		}
		cached, err := readCachedMD(path)
		if err != nil {
			return err
		}
		if !cached.badMeta {
			scan(cached.url)
		}
		return nil
	})
	if e != nil {
		return 0, e
	}
	rows, e := db.Query("SELECT body FROM drafts")
	if e != nil {
		return 0, e
	}
	defer rows.Close()
	for rows.Next() {
		var body string
		if e = rows.Scan(&body); e != nil {
			return 0, e
		}
		p := Post{Text: body}
		if meta(&p) == nil {
			scan(p.URL)
		}
	}
	if e = rows.Err(); e != nil {
		return 0, e
	}
	var reserved int
	if e = db.QueryRow("SELECT coalesce(max(id),0) FROM numbers").Scan(&reserved); e != nil {
		return 0, e
	}
	if reserved > max {
		max = reserved
	}
	if max >= math.MaxInt {
		return 0, fmt.Errorf("短链编号已达上限")
	}
	return max + 1, nil
}

func urlConflict(file, targetURL string) (bool, error) {
	contentDir := filepath.Join(cfg.SiteDir, "content")
	targetRel := filepath.Clean(filepath.Join("blog", file))
	conflict := false
	err := filepath.WalkDir(contentDir, func(path string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if conflict || !d.Type().IsRegular() || !strings.HasSuffix(path, ".md") {
			return nil
		}
		rel, err := filepath.Rel(contentDir, path)
		if err != nil {
			return err
		}
		if filepath.Clean(rel) == targetRel {
			return nil
		}
		cached, err := readCachedMD(path)
		if err != nil {
			return err
		}
		if !cached.badMeta && cached.url == targetURL {
			conflict = true
		}
		return nil
	})
	if err != nil || conflict {
		return conflict, err
	}
	rows, err := db.Query("SELECT body FROM drafts WHERE file!=?", file)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var body string
		if err := rows.Scan(&body); err != nil {
			return false, err
		}
		q := Post{Text: body}
		if meta(&q) == nil && q.URL == targetURL {
			return true, nil
		}
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	return false, nil
}

func writeJSON(w http.ResponseWriter, r *http.Request, status int, v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		if r.Method != http.MethodHead {
			_, _ = w.Write([]byte(`{"error":"序列化失败"}`))
		}
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Vary", "Accept-Encoding")
	body := raw
	if len(raw) >= 512 && acceptsGzip(r.Header.Get("Accept-Encoding")) {
		var buf bytes.Buffer
		zw := gzipPool.Get().(*gzip.Writer)
		zw.Reset(&buf)
		_, werr := zw.Write(raw)
		cerr := zw.Close()
		zw.Reset(io.Discard)
		gzipPool.Put(zw)
		if werr == nil && cerr == nil {
			body = buf.Bytes()
			w.Header().Set("Content-Encoding", "gzip")
		}
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(body)
}

func api(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	reply := func(v any) { writeJSON(w, r, http.StatusOK, v) }
	bad := func(status int, s string) { writeJSON(w, r, status, map[string]string{"error": s}) }
	if r.URL.Path == "/api/health" {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodPost:
			reply(true)
		default:
			w.Header().Set("Allow", "GET, HEAD, POST")
			bad(http.StatusMethodNotAllowed, "不允许的请求方法")
		}
		return
	}
	if r.URL.Path == "/api/upload" {
		handleUpload(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/update/") {
		handleUpdate(w, r)
		return
	}
	if err := verifyRequest(r, cfg); err != nil {
		bad(403, err.Error())
		return
	}
	var x Input
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&x) != nil {
		bad(400, "请求无效或超过 2 MiB")
		return
	}

	if r.URL.Path == "/api/login" {
		select {
		case loginSem <- struct{}{}:
			defer func() { <-loginSem }()
		default:
			bad(429, "请稍后重试")
			return
		}
		mu.Lock()
		if time.Now().Before(retry) {
			mu.Unlock()
			bad(429, "请稍后重试")
			return
		}
		var hash []byte
		e := db.QueryRow("SELECT hash FROM admin WHERE id=1").Scan(&hash)
		setup := e == sql.ErrNoRows
		if e != nil && !setup {
			mu.Unlock()
			bad(500, "数据库错误")
			return
		}
		sessionKey, _, err := sessionFor(r)
		mu.Unlock()
		if err != nil {
			bad(500, "读取会话失败")
			return
		}

		var newHash []byte
		var authErr error
		if setup {
			if utf8.RuneCountInString(x.Password) < 12 || len(x.Password) > 72 {
				bad(400, "密码需要至少 12 个字符且不超过 72 字节")
				return
			}
			newHash, e = bcrypt.GenerateFromPassword([]byte(x.Password), 12)
			if e != nil {
				bad(500, "初始化失败")
				return
			}
		} else {
			authErr = bcrypt.CompareHashAndPassword(hash, []byte(x.Password))
		}

		mu.Lock()
		defer mu.Unlock()
		if time.Now().Before(retry) {
			bad(429, "请稍后重试")
			return
		}
		var curHash []byte
		e = db.QueryRow("SELECT hash FROM admin WHERE id=1").Scan(&curHash)
		curSetup := e == sql.ErrNoRows
		if e != nil && !curSetup {
			bad(500, "数据库错误")
			return
		}
		if setup {
			if !curSetup {
				bad(409, "管理员密码已初始化，请使用登录")
				return
			}
			if _, e = db.Exec("INSERT INTO admin VALUES(1,?)", newHash); e != nil {
				bad(500, "初始化失败")
				return
			}
		} else {
			if curSetup || authErr != nil || !bytes.Equal(curHash, hash) {
				failed++
				if failed >= 5 {
					retry = time.Now().Add(time.Minute)
					failed = 0
				}
				bad(401, "密码错误")
				return
			}
		}
		failed = 0
		csrf, e := loginSession(w, sessionKey)
		if e != nil {
			bad(500, "登录会话保存失败")
			return
		}
		posts, err := list()
		if err != nil {
			log.Printf("login list failed: %v", err)
		}
		st, err := savedTags()
		if err != nil {
			log.Printf("login savedTags failed: %v", err)
		}
		reply(map[string]any{"token": csrf, "posts": posts, "tags": st, "publicURL": cfg.PublicURL})
		return
	}

	if r.URL.Path == "/api/preview" {
		select {
		case previewSem <- struct{}{}:
			defer func() { <-previewSem }()
		default:
			bad(429, "预览请求过多，请稍后重试")
			return
		}
	}

	mu.Lock()
	locked := true
	unlock := func() {
		if locked {
			locked = false
			mu.Unlock()
		}
	}
	defer unlock()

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
		pub := ""
		if auth {
			token = csrf
			pub = cfg.PublicURL
		}
		var posts []Post
		var st []string
		if auth {
			var err error
			posts, err = list()
			if err != nil {
				log.Printf("status list failed: %v", err)
			}
			st, err = savedTags()
			if err != nil {
				log.Printf("status savedTags failed: %v", err)
			}
		}
		reply(map[string]any{"setup": setup, "token": token, "posts": posts, "tags": st, "publicURL": pub})
		return
	}
	if !auth || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-CSRF")), []byte(csrf)) != 1 {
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
	case "/api/tags":
		ts, e := handleTagsList()
		if e != nil {
			bad(500, "读取标签失败")
			return
		}
		reply(ts)
	case "/api/tags/add":
		res, code, e := handleTagsAdd(x.Tag)
		if e != nil {
			bad(code, e.Error())
			return
		}
		reply(res)
	case "/api/tags/rename":
		res, code, e := handleTagsRename(r.Context(), x.Tag, x.NewTag)
		if e != nil {
			bad(code, e.Error())
			return
		}
		reply(res)
	case "/api/tags/delete":
		res, code, e := handleTagsDelete(r.Context(), x.Tag)
		if e != nil {
			bad(code, e.Error())
			return
		}
		reply(res)
	case "/api/releases":
		rs, e := listReleaseInfos(cfg.ReleasesDir)
		if e != nil {
			bad(500, "读取发布版本失败")
			return
		}
		reply(rs)
	case "/api/rollback":
		if e := rollbackRelease(cfg.ReleasesDir, x.Release, cfg.PublicDir); e != nil {
			code := 400
			if strings.Contains(e.Error(), "失败") {
				code = 500
			}
			bad(code, e.Error())
			return
		}
		if histErr := recordHistory(db, time.Now().Format("2006-01-02 15:04")+" · 回滚至 "+x.Release+" · 已回滚"); histErr != nil {
			log.Printf("record history failed: %v", histErr)
		}
		enforceDBPermissions(cfg.DataDir)
		rs, e := listReleaseInfos(cfg.ReleasesDir)
		if e != nil {
			bad(500, "读取发布版本失败")
			return
		}
		hist, e := loadHistory()
		if e != nil {
			bad(500, "读取构建记录失败")
			return
		}
		reply(map[string]any{"releases": rs, "history": hist})
	case "/api/history":
		h, e := loadHistory()
		if e != nil {
			bad(500, "读取失败")
			return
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
		p, e := load(f)
		if e != nil {
			bad(500, "读取失败")
			return
		}
		reply(p)
	case "/api/discard":
		if !valid.MatchString(x.File) || x.File == "_index.md" {
			bad(400, "路径无效")
			return
		}
		if _, e := db.Exec("DELETE FROM drafts WHERE file=?", x.File); e != nil {
			bad(500, "放弃草稿失败")
			return
		}
		p, e := load(x.File)
		if os.IsNotExist(e) {
			reply(map[string]any{"deleted": true, "file": x.File})
			return
		}
		if e != nil {
			bad(500, "读取失败")
			return
		}
		reply(p)
	case "/api/delete":
		if !valid.MatchString(x.File) || x.File == "_index.md" {
			bad(400, "路径无效")
			return
		}
		p, e := load(x.File)
		if e != nil {
			bad(404, "文章不存在")
			return
		}
		blogPath, e := safeBlogPath(cfg.SiteDir, x.File)
		if e != nil {
			bad(400, "路径无效")
			return
		}
		b, diskErr := os.ReadFile(blogPath)
		if (diskErr != nil && !os.IsNotExist(diskErr)) || digest(b) != x.Base || p.Base != x.Base || r.Header.Get("X-Revision") != digest([]byte(p.Text)) {
			bad(409, "内容已变化，请复制当前内容后重新加载")
			return
		}
		title := p.Title
		if title == "" {
			title = x.File
		}
		if os.IsNotExist(diskErr) {
			if _, e := db.Exec("DELETE FROM drafts WHERE file=?", x.File); e != nil {
				bad(500, "删除草稿失败")
				return
			}
			enforceDBPermissions(cfg.DataDir)
			reply(map[string]any{"deleted": true, "file": x.File})
			return
		}
		dbFailed := false
		commitDB := func() error {
			tx, err := db.Begin()
			if err != nil {
				dbFailed = true
				return fmt.Errorf("更新数据库失败")
			}
			defer tx.Rollback()
			if _, err := tx.Exec("DELETE FROM drafts WHERE file=?", x.File); err != nil {
				dbFailed = true
				return fmt.Errorf("删除草稿记录失败")
			}
			msg := time.Now().Format("2006-01-02 15:04") + " · " + title + " · 已删除"
			if err := recordHistory(tx, msg); err != nil {
				dbFailed = true
				return fmt.Errorf("记录构建历史失败")
			}
			if err := tx.Commit(); err != nil {
				dbFailed = true
				return fmt.Errorf("提交删除失败")
			}
			return nil
		}
		change := []diskFileChange{{
			file:     x.File,
			dest:     blogPath,
			oldBytes: b,
			remove:   true,
		}}
		if cfg.HugoBinary != "" {
			if err := publishStagedChanges(r.Context(), change, commitDB); err != nil {
				code := 422
				if dbFailed {
					code = 500
				}
				bad(code, err.Error())
				return
			}
		} else {
			if err := os.Remove(blogPath); err != nil && !os.IsNotExist(err) {
				bad(500, "删除文章失败")
				return
			}
			invalidateMDCache(blogPath)
			if err := commitDB(); err != nil {
				_ = atomicWriteFile(blogPath, b, 0644)
				bad(500, err.Error())
				return
			}
			enforceDBPermissions(cfg.DataDir)
		}
		reply(map[string]any{"deleted": true, "file": x.File})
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
		blogPath, e := safeBlogPath(cfg.SiteDir, x.File)
		if e != nil {
			bad(400, "路径无效")
			return
		}
		b, diskErr := os.ReadFile(blogPath)
		if (diskErr != nil && !os.IsNotExist(diskErr)) || digest(b) != x.Base || p.Base != x.Base || r.Header.Get("X-Revision") != digest([]byte(p.Text)) {
			bad(409, "内容已变化，请复制当前内容后重新加载")
			return
		}
		p.Text = x.Text
		if r.URL.Path == "/api/save" {
			if diskErr == nil && digest([]byte(p.Text)) == p.Base {
				_, e = db.Exec("DELETE FROM drafts WHERE file=?", p.File)
			} else {
				_, e = db.Exec("INSERT OR REPLACE INTO drafts VALUES(?,?,?)", p.File, p.Text, p.Base)
			}
			if e != nil {
				bad(500, "暂存失败")
				return
			}
			p, e = load(p.File)
			if e != nil {
				bad(500, "读取失败")
				return
			}
			reply(p)
			return
		}
		if meta(&p) != nil || !short.MatchString(p.URL) {
			bad(400, "请检查标题、属性和 /p/数字/ 短链")
			return
		}
		conflict, e := urlConflict(p.File, p.URL)
		if e != nil {
			bad(500, "读取失败")
			return
		}
		if conflict {
			bad(409, "短链已占用")
			return
		}
		preview := r.URL.Path == "/api/preview"
		if preview {
			rel := filepath.Join("content", "blog", p.File)
			stageDir, stageErr := prepareStage(r.Context(), map[string][]byte{rel: []byte(p.Text)})
			if stageErr != nil {
				bad(422, stageErr.Error())
				return
			}
			targetURL := p.URL
			unlock()
			defer os.RemoveAll(stageDir)
			page, buildErr := runHugoPreview(r.Context(), stageDir, targetURL)
			if buildErr != nil {
				bad(422, buildErr.Error())
				return
			}
			reply(page)
			return
		}
		if p.Draft {
			bad(400, "发布前请把 draft 改为 false")
			return
		}
		_, e = build(r.Context(), p, false)
		result := "已发布"
		if e != nil {
			result = e.Error()
		}
		if histErr := recordHistory(db, time.Now().Format("2006-01-02 15:04")+" · "+p.Title+" · "+result); histErr != nil {
			log.Printf("record history failed: %v", histErr)
		}
		if e != nil {
			bad(422, e.Error())
			return
		}
		p, e = load(p.File)
		if e != nil {
			bad(500, "读取失败")
			return
		}
		reply(p)
	default:
		bad(404, "无此接口")
	}
}

func loadHistory() ([]string, error) {
	rows, e := db.Query("SELECT msg FROM history ORDER BY rowid DESC LIMIT 30")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	h := []string{}
	for rows.Next() {
		var s string
		if e = rows.Scan(&s); e != nil {
			return nil, e
		}
		h = append(h, s)
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}
	return h, nil
}

func main() {
	loaded, err := loadConfig()
	if err != nil {
		log.Fatal(err)
	}
	cfg = loaded
	cleanupStages(cfg.ReleasesDir)
	dbPath := filepath.Join(cfg.DataDir, "wish.db")
	var e error
	db, e = sql.Open("sqlite3", "file:"+filepath.ToSlash(dbPath))
	if e != nil {
		log.Fatal(e)
	}
	defer db.Close()
	if e = configureDB(db); e != nil {
		log.Fatal(e)
	}
	for _, s := range []string{"CREATE TABLE IF NOT EXISTS admin(id INTEGER PRIMARY KEY,hash BLOB)", "CREATE TABLE IF NOT EXISTS drafts(file TEXT PRIMARY KEY,body TEXT,base TEXT)", "CREATE TABLE IF NOT EXISTS numbers(id INTEGER PRIMARY KEY)", "CREATE TABLE IF NOT EXISTS history(msg TEXT)"} {
		if _, e = db.Exec(s); e != nil {
			log.Fatal(e)
		}
	}
	bgCtx, stopBg := context.WithCancel(context.Background())
	defer stopBg()
	initTags()
	initSessions(bgCtx)
	enforceDBPermissions(cfg.DataDir)
	staticHandler(http.DefaultServeMux)
	http.HandleFunc("/images/", serveSiteImages)
	http.HandleFunc("/api/", api)
	srv := &http.Server{
		Addr:              cfg.Bind + ":" + cfg.Port,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      90 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Frame-Options", "DENY")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Cache-Control", "no-store")
			http.DefaultServeMux.ServeHTTP(w, r)
		}),
	}
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		sig := <-sigCh
		log.Printf("received %s, shutting down", sig)
		stopBg()
		ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			log.Printf("shutdown error: %v", err)
		}
	}()
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}

