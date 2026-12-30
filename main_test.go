package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func setupTestEnv(t *testing.T) (string, func()) {
	t.Helper()
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dataDir := filepath.Join(tmp, "data")
	siteDir := filepath.Join(tmp, "site")
	releasesDir := filepath.Join(tmp, "releases")
	publicDir := filepath.Join(tmp, "public")
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(siteDir, "content/blog"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(releasesDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	oldDB, oldCfg, oldRetry, oldFailed, oldHook := db, cfg, retry, failed, afterReleaseSwitchHook
	cfg = Config{
		BaseDir:      tmp,
		SiteDir:      siteDir,
		DataDir:      dataDir,
		PublicDir:    publicDir,
		ReleasesDir:  releasesDir,
		AllowedHosts: map[string]bool{"127.0.0.1:55531": true},
		CookieSecure: false,
		TrustProxy:   false,
		Bind:         "127.0.0.1",
		Port:         "55530",
	}
	afterReleaseSwitchHook = nil
	clearMDCache()
	retry = time.Time{}
	failed = 0
	db, err = sql.Open("sqlite3", "file:"+filepath.ToSlash(filepath.Join(dataDir, "wish.db")))
	if err != nil {
		os.Chdir(origWD)
		t.Fatal(err)
	}
	if err := configureDB(db); err != nil {
		db.Close()
		os.Chdir(origWD)
		t.Fatal(err)
	}
	for _, s := range []string{
		"CREATE TABLE IF NOT EXISTS admin(id INTEGER PRIMARY KEY,hash BLOB)",
		"CREATE TABLE IF NOT EXISTS drafts(file TEXT PRIMARY KEY,body TEXT,base TEXT)",
		"CREATE TABLE IF NOT EXISTS numbers(id INTEGER PRIMARY KEY)",
		"CREATE TABLE IF NOT EXISTS history(msg TEXT)",
	} {
		if _, err := db.Exec(s); err != nil {
			db.Close()
			os.Chdir(origWD)
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	initTags()
	initSessions(ctx)
	enforceDBPermissions(dataDir)
	return tmp, func() {
		cancel()
		db.Close()
		db, cfg, retry, failed, afterReleaseSwitchHook = oldDB, oldCfg, oldRetry, oldFailed, oldHook
		os.Chdir(origWD)
	}
}

func apiCall(t *testing.T, path string, body any, cookie *http.Cookie, csrf, rev string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:55531/api/"+path, bytes.NewReader(b))
	req.Host = "127.0.0.1:55531"
	req.Header.Set("Origin", "http://127.0.0.1:55531")
	req.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if csrf != "" {
		req.Header.Set("X-CSRF", csrf)
	}
	if rev != "" {
		req.Header.Set("X-Revision", rev)
	}
	rec := httptest.NewRecorder()
	api(rec, req)
	var out map[string]any
	json.Unmarshal(rec.Body.Bytes(), &out)
	return rec, out
}

func TestMetaParsing(t *testing.T) {
	// Missing date should not produce "<nil>"
	p := Post{Text: "+++\ntitle = \"No Date\"\nurl = \"/p/1/\"\n+++\nBody"}
	if err := meta(&p); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if p.Date != "" || p.RawDate != "" {
		t.Fatalf("expected empty date, got Date=%q RawDate=%q", p.Date, p.RawDate)
	}

	// Non-ASCII date should truncate by runes without corrupting UTF-8
	p = Post{Text: "+++\ntitle = \"CN Date\"\ndate = \"2025年12月01日星期一\"\nurl = \"/p/2/\"\n+++\n"}
	if err := meta(&p); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !utf8.ValidString(p.Date) || utf8.RuneCountInString(p.Date) != 10 {
		t.Fatalf("bad rune truncation: %q", p.Date)
	}
	if p.Date != "2025年12月01" {
		t.Fatalf("got %q", p.Date)
	}

	// Empty YAML frontmatter should not swallow body up to next ---
	p = Post{Text: "---\n---\nHello\n---\nWorld\n"}
	err := meta(&p)
	if err == nil || p.Format != "YAML" {
		t.Fatalf("expected empty YAML title error with Format=YAML, got err=%v format=%q", err, p.Format)
	}

	// Empty TOML frontmatter
	p = Post{Text: "+++\n+++\nBody"}
	err = meta(&p)
	if err == nil || p.Format != "TOML" {
		t.Fatalf("expected empty TOML title error with Format=TOML, got err=%v format=%q", err, p.Format)
	}

	// YAML case-insensitive keys
	p = Post{Text: "---\nTitle: \"Mixed\"\nURL: /p/3/\nTags: [Go, Hugo]\nDraft: true\nDate: \"2025-12-03T10:00:00Z\"\n---\nBody"}
	if err := meta(&p); err != nil {
		t.Fatalf("unexpected YAML error: %v", err)
	}
	if p.Title != "Mixed" || p.URL != "/p/3/" || len(p.Tags) != 2 || !p.Draft || p.Date != "2025-12-03" {
		t.Fatalf("unexpected parsed fields: %+v", p)
	}

	// Multiline string containing delimiter-like prefix and BOM/CRLF
	p = Post{Text: "\xef\xbb\xbf+++\r\ntitle = \"Multi\"\r\ndesc = \"\"\"\r\n+++not-end\r\n\"\"\"\r\nurl = \"/p/4/\"\r\n+++\r\nBody"}
	if err := meta(&p); err != nil {
		t.Fatalf("unexpected multiline error: %v", err)
	}
	if p.Title != "Multi" || p.URL != "/p/4/" {
		t.Fatalf("unexpected parsed fields: %+v", p)
	}
}

func TestNextOverflowProtection(t *testing.T) {
	_, cleanup := setupTestEnv(t)
	defer cleanup()

	// Huge 20-digit URL should be ignored by short regex and not overflow
	huge := "+++\ntitle = \"Huge\"\nurl = \"/p/99999999999999999999/\"\n+++\n"
	if err := os.WriteFile("site/content/blog/huge.md", []byte(huge), 0644); err != nil {
		t.Fatal(err)
	}
	n, err := next()
	if err != nil || n != 1 {
		t.Fatalf("expected next()=1, got %d, err=%v", n, err)
	}

	// Direct math.MaxInt in numbers table must error instead of wrapping negative
	if _, err := db.Exec("INSERT INTO numbers VALUES(?)", int64(math.MaxInt)); err != nil {
		t.Fatal(err)
	}
	if _, err := next(); err == nil {
		t.Fatal("expected overflow error when numbers contains math.MaxInt")
	}
}

func TestURLConflictChecksDiskAndOtherDirs(t *testing.T) {
	_, cleanup := setupTestEnv(t)
	defer cleanup()

	postA := "+++\ntitle = \"A\"\nurl = \"/p/1/\"\n+++\n"
	if err := os.WriteFile("site/content/blog/a.md", []byte(postA), 0644); err != nil {
		t.Fatal(err)
	}
	otherPage := "---\ntitle: \"Other\"\nurl: /p/2/\n---\n"
	if err := os.MkdirAll("site/content/pages", 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("site/content/pages/about.md", []byte(otherPage), 0644); err != nil {
		t.Fatal(err)
	}
	// Draft moves A from /p/1/ to /p/99/, but disk still has A at /p/1/
	draftA := "+++\ntitle = \"A\"\nurl = \"/p/99/\"\n+++\n"
	if _, err := db.Exec("INSERT INTO drafts VALUES(?,?,?)", "a.md", draftA, digest([]byte(postA))); err != nil {
		t.Fatal(err)
	}

	conflict, err := urlConflict("b.md", "/p/1/")
	if err != nil || !conflict {
		t.Fatalf("expected conflict with disk URL masked by draft, got conflict=%v err=%v", conflict, err)
	}
	conflict, err = urlConflict("b.md", "/p/99/")
	if err != nil || !conflict {
		t.Fatalf("expected conflict with draft URL, got conflict=%v err=%v", conflict, err)
	}
	conflict, err = urlConflict("b.md", "/p/2/")
	if err != nil || !conflict {
		t.Fatalf("expected conflict with content/pages URL, got conflict=%v err=%v", conflict, err)
	}
	conflict, err = urlConflict("a.md", "/p/1/")
	if err != nil || conflict {
		t.Fatalf("expected no self-conflict, got conflict=%v err=%v", conflict, err)
	}
}

func TestListDeterministicSorting(t *testing.T) {
	_, cleanup := setupTestEnv(t)
	defer cleanup()

	write := func(name, date string) {
		body := "+++\ntitle = \"" + name + "\"\ndate = \"" + date + "\"\nurl = \"/p/1/\"\n+++\n"
		if err := os.WriteFile(filepath.Join("site/content/blog", name), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("c.md", "2025-12-01T10:00:00Z")
	write("a.md", "2025-12-01T10:00:00Z")
	write("b.md", "2025-12-01T12:00:00Z")

	ps, err := list()
	if err != nil {
		t.Fatal(err)
	}
	got := []string{ps[0].File, ps[1].File, ps[2].File}
	want := []string{"b.md", "a.md", "c.md"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestPasswordValidationAndSaveRevertAndDiscard(t *testing.T) {
	_, cleanup := setupTestEnv(t)
	defer cleanup()

	// 4 Chinese characters = 12 UTF-8 bytes, must be rejected (< 12 runes)
	rec, _ := apiCall(t, "login", map[string]string{"Password": "密码测试"}, nil, "", "")
	if rec.Code != 400 {
		t.Fatalf("expected 400 for 4 CJK chars, got %d", rec.Code)
	}
	// > 72 bytes must be rejected
	rec, _ = apiCall(t, "login", map[string]string{"Password": strings.Repeat("a", 73)}, nil, "", "")
	if rec.Code != 400 {
		t.Fatalf("expected 400 for 73-byte password, got %d", rec.Code)
	}
	// 12 ASCII characters must succeed
	rec, out := apiCall(t, "login", map[string]string{"Password": "validpass123"}, nil, "", "")
	if rec.Code != 200 {
		t.Fatalf("expected 200 for valid password, got %d (%v)", rec.Code, out)
	}
	cookie := rec.Result().Cookies()[0]
	csrf := out["token"].(string)

	// Prepare disk post
	diskText := "+++\ntitle = \"Original\"\nurl = \"/p/1/\"\n+++\nHello"
	if err := os.WriteFile("site/content/blog/a.md", []byte(diskText), 0644); err != nil {
		t.Fatal(err)
	}
	p, err := load("a.md")
	if err != nil {
		t.Fatal(err)
	}
	// Save modified content -> creates draft
	modText := diskText + " world"
	p.Text = modText
	rec, saved := apiCall(t, "save", p, cookie, csrf, digest([]byte(diskText)))
	if rec.Code != 200 || saved["Pending"] != true {
		t.Fatalf("expected Pending=true after save, got %d %v", rec.Code, saved)
	}
	// Revert content back to diskText -> deletes draft
	p.Text = diskText
	rec, reverted := apiCall(t, "save", p, cookie, csrf, digest([]byte(modText)))
	if rec.Code != 200 || reverted["Pending"] != false {
		t.Fatalf("expected Pending=false after revert, got %d %v", rec.Code, reverted)
	}
	var cnt int
	db.QueryRow("SELECT count(*) FROM drafts WHERE file='a.md'").Scan(&cnt)
	if cnt != 0 {
		t.Fatalf("expected draft deleted after revert, got count=%d", cnt)
	}

	// Create draft, then modify disk externally -> Conflict=true & 409, then /api/discard recovers
	p.Text = modText
	rec, _ = apiCall(t, "save", p, cookie, csrf, digest([]byte(diskText)))
	if rec.Code != 200 {
		t.Fatalf("expected 200 saving draft, got %d", rec.Code)
	}
	extText := diskText + " external"
	if err := os.WriteFile("site/content/blog/a.md", []byte(extText), 0644); err != nil {
		t.Fatal(err)
	}
	conflicted, err := load("a.md")
	if err != nil || !conflicted.Conflict {
		t.Fatalf("expected Conflict=true, got %+v err=%v", conflicted, err)
	}
	rec, _ = apiCall(t, "save", conflicted, cookie, csrf, digest([]byte(modText)))
	if rec.Code != 409 {
		t.Fatalf("expected 409 on stale draft save, got %d", rec.Code)
	}
	rec, discarded := apiCall(t, "discard", map[string]string{"File": "a.md"}, cookie, csrf, "")
	if rec.Code != 200 || discarded["Text"] != extText || discarded["Conflict"] != false || discarded["Pending"] != false {
		t.Fatalf("expected discard to return fresh disk file, got %d %v", rec.Code, discarded)
	}

	// Discard draft whose disk file does not exist -> deleted: true
	if _, err := db.Exec("INSERT INTO drafts VALUES(?,?,?)", "gone.md", modText, digest(nil)); err != nil {
		t.Fatal(err)
	}
	rec, del := apiCall(t, "discard", map[string]string{"File": "gone.md"}, cookie, csrf, "")
	if rec.Code != 200 || del["deleted"] != true {
		t.Fatalf("expected deleted=true for orphan draft, got %d %v", rec.Code, del)
	}
}

func TestStaticHandlerMethodAndGzipQ(t *testing.T) {
	if acceptsGzip("gzip;q=0") || acceptsGzip("gzip; q=0.0, br") {
		t.Fatal("expected gzip;q=0 to be rejected")
	}
	if !acceptsGzip("deflate, gzip;q=0.5") || !acceptsGzip("gzip") {
		t.Fatal("expected gzip to be accepted")
	}

	mux := http.NewServeMux()
	staticHandler(mux)

	// POST to static path should return 405
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" {
		t.Fatalf("expected 405 Allow GET, HEAD, got %d Allow=%q", rec.Code, rec.Header().Get("Allow"))
	}

	// HEAD should return 200 with empty body
	req = httptest.NewRequest(http.MethodHead, "/", nil)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Fatalf("expected 200 empty body for HEAD, got %d len=%d", rec.Code, rec.Body.Len())
	}

	// gzip;q=0 should not set Content-Encoding: gzip
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept-Encoding", "gzip;q=0")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != "" {
		t.Fatalf("unexpected gzip encoding: %q", rec.Header().Get("Content-Encoding"))
	}
}

func TestCleanupStagesCleansOnlyTemps(t *testing.T) {
	_, cleanup := setupTestEnv(t)
	defer cleanup()

	stageDir := filepath.Join(cfg.ReleasesDir, ".stage-abc")
	tmpLink := filepath.Join(cfg.ReleasesDir, ".link-tmp-xyz")
	relDir := filepath.Join(cfg.ReleasesDir, "release-20261229-120000-000000001")
	if err := os.MkdirAll(stageDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(relDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Base(relDir), tmpLink); err != nil {
		t.Fatal(err)
	}
	cleanupStages(cfg.ReleasesDir)

	if _, err := os.Stat(stageDir); !os.IsNotExist(err) {
		t.Fatalf("expected .stage-abc removed, got err=%v", err)
	}
	if _, err := os.Lstat(tmpLink); !os.IsNotExist(err) {
		t.Fatalf("expected .link-tmp-xyz removed, got err=%v", err)
	}
	if _, err := os.Stat(relDir); err != nil {
		t.Fatalf("expected release dir preserved, got err=%v", err)
	}
}

func TestRewriteFrontmatterTags(t *testing.T) {
	// TOML multiline
	tomlIn := "+++\ntitle = \"A\"\ntags = [\n  \"go\", # keep [1]\n  \"hugo\",\n]\n+++\nBody\n"
	tomlOut, err := rewriteFrontmatterTags(tomlIn, []string{"hugo"})
	if err != nil {
		t.Fatalf("toml rewrite failed: %v", err)
	}
	if !strings.Contains(tomlOut, `tags = ["hugo"]`) || !strings.HasSuffix(tomlOut, "\n+++\nBody\n") {
		t.Fatalf("unexpected toml output: %q", tomlOut)
	}

	// YAML block list with comments
	yamlIn := "---\ntitle: B\ntags:\n  - Go\n  # note\n  - VPS\n---\nHello\n"
	yamlOut, err := rewriteFrontmatterTags(yamlIn, []string{"VPS"})
	if err != nil {
		t.Fatalf("yaml rewrite failed: %v", err)
	}
	if !strings.Contains(yamlOut, `tags: ["VPS"]`) || !strings.HasSuffix(yamlOut, "\n---\nHello\n") {
		t.Fatalf("unexpected yaml output: %q", yamlOut)
	}

	// Missing tags + CRLF + BOM
	crlfIn := "\xef\xbb\xbf+++\r\ntitle = \"C\"\r\n+++\r\nLine1\r\nLine2"
	crlfOut, err := rewriteFrontmatterTags(crlfIn, []string{})
	if err != nil {
		t.Fatalf("crlf rewrite failed: %v", err)
	}
	if !strings.HasPrefix(crlfOut, "\xef\xbb\xbf+++\r\ntags = []\r\ntitle = \"C\"\r\n+++\r\nLine1\r\nLine2") {
		t.Fatalf("unexpected crlf output: %q", crlfOut)
	}
}

func TestTagAddAndDeleteAPI(t *testing.T) {
	_, cleanup := setupTestEnv(t)
	defer cleanup()

	rec, out := apiCall(t, "login", map[string]string{"Password": "validpass123"}, nil, "", "")
	if rec.Code != 200 {
		t.Fatalf("login failed: %d %v", rec.Code, out)
	}
	cookie := rec.Result().Cookies()[0]
	csrf := out["token"].(string)

	// Invalid tags rejected
	rec, _ = apiCall(t, "tags/add", map[string]string{"Tag": "   "}, cookie, csrf, "")
	if rec.Code != 400 {
		t.Fatalf("expected 400 for blank tag, got %d", rec.Code)
	}

	// Add unused tag + dedupe
	rec, add1 := apiCall(t, "tags/add", map[string]string{"Tag": "VPS"}, cookie, csrf, "")
	if rec.Code != 200 || add1["existed"] != false || add1["tag"] != "VPS" {
		t.Fatalf("add VPS failed: %d %v", rec.Code, add1)
	}
	rec, add2 := apiCall(t, "tags/add", map[string]string{"Tag": "vps"}, cookie, csrf, "")
	if rec.Code != 200 || add2["existed"] != true || add2["tag"] != "VPS" {
		t.Fatalf("dedupe vps failed: %d %v", rec.Code, add2)
	}

	// Prepare TOML disk post, YAML disk post, and pending draft sharing tag "Go"
	tomlPost := "+++\ntitle = \"Toml\"\nurl = \"/p/1/\"\ntags = [\"Go\", \"De\"]\n+++\nOne"
	yamlPost := "---\ntitle: Yaml\nurl: /p/2/\ntags:\n  - go\n  - HK\n---\nTwo"
	if err := os.WriteFile("site/content/blog/t.md", []byte(tomlPost), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("site/content/blog/y.md", []byte(yamlPost), 0644); err != nil {
		t.Fatal(err)
	}
	draftText := yamlPost + "\nDraft edit"
	if _, err := db.Exec("INSERT INTO drafts VALUES(?,?,?)", "y.md", draftText, digest([]byte(yamlPost))); err != nil {
		t.Fatal(err)
	}

	// Delete unused tag "VPS"
	rec, delUnused := apiCall(t, "tags/delete", map[string]string{"Tag": "VPS"}, cookie, csrf, "")
	if rec.Code != 200 || delUnused["updated"].(float64) != 0 {
		t.Fatalf("delete unused tag failed: %d %v", rec.Code, delUnused)
	}

	// Delete tag "go" across TOML, YAML, and draft (must not leave Conflict=true)
	rec, delGo := apiCall(t, "tags/delete", map[string]string{"Tag": "go"}, cookie, csrf, "")
	if rec.Code != 200 || delGo["updated"].(float64) != 2 {
		t.Fatalf("delete go failed: %d %v", rec.Code, delGo)
	}
	tb, _ := os.ReadFile("site/content/blog/t.md")
	if strings.Contains(strings.ToLower(string(tb)), `"go"`) || !strings.Contains(string(tb), `"De"`) {
		t.Fatalf("unexpected t.md after delete: %q", string(tb))
	}
	yb, _ := os.ReadFile("site/content/blog/y.md")
	if strings.Contains(strings.ToLower(string(yb)), "go") || !strings.Contains(string(yb), "HK") {
		t.Fatalf("unexpected y.md after delete: %q", string(yb))
	}
	yp, err := load("y.md")
	if err != nil || yp.Conflict || !yp.Pending || len(yp.Tags) != 1 || yp.Tags[0] != "HK" {
		t.Fatalf("unexpected draft state after delete: %+v err=%v", yp, err)
	}
}

func TestLoginReturnsPostsAndTagsAndGzipAPI(t *testing.T) {
	_, cleanup := setupTestEnv(t)
	defer cleanup()

	// Seed an article large enough to trigger gzip (>= 512 bytes) and verify DB permissions
	largeBody := strings.Repeat("这是一段用于验证 gzip 压缩的中文内容。", 40)
	post := "+++\ntitle = \"Gzip Post\"\nurl = \"/p/1/\"\ndate = \"2025-12-01T10:00:00Z\"\ntags = [\"Alpha\"]\n+++\n" + largeBody
	if err := os.WriteFile("site/content/blog/big.md", []byte(post), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO tags(name) VALUES(?)", "UnusedGlobal"); err != nil {
		t.Fatal(err)
	}
	enforceDBPermissions(cfg.DataDir)

	// Fresh setup login returns token, posts, and saved tags
	rec, out := apiCall(t, "login", map[string]string{"Password": "validpass123"}, nil, "", "")
	if rec.Code != 200 {
		t.Fatalf("login failed: %d %v", rec.Code, out)
	}
	if out["token"] == "" {
		t.Fatalf("expected csrf token in login response")
	}
	tagsRaw, ok := out["tags"].([]any)
	if !ok || len(tagsRaw) != 1 || tagsRaw[0] != "UnusedGlobal" {
		t.Fatalf("expected UnusedGlobal in login tags, got %#v", out["tags"])
	}
	postsRaw, ok := out["posts"].([]any)
	if !ok || len(postsRaw) != 1 {
		t.Fatalf("expected 1 post in login response, got %#v", out["posts"])
	}
	cookie := rec.Result().Cookies()[0]
	csrf := out["token"].(string)

	// Subsequent password login also returns tags and posts
	rec, out2 := apiCall(t, "login", map[string]string{"Password": "validpass123"}, nil, "", "")
	if rec.Code != 200 {
		t.Fatalf("re-login failed: %d %v", rec.Code, out2)
	}
	if tags2, ok := out2["tags"].([]any); !ok || len(tags2) != 1 || tags2[0] != "UnusedGlobal" {
		t.Fatalf("expected UnusedGlobal in re-login tags, got %#v", out2["tags"])
	}
	cookie = rec.Result().Cookies()[0]
	csrf = out2["token"].(string)

	// Request /api/list with Accept-Encoding: gzip -> compressed
	reqGz := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:55531/api/list", bytes.NewReader([]byte("{}")))
	reqGz.Host = "127.0.0.1:55531"
	reqGz.Header.Set("Origin", "http://127.0.0.1:55531")
	reqGz.Header.Set("Content-Type", "application/json")
	reqGz.Header.Set("Accept-Encoding", "gzip")
	reqGz.Header.Set("X-CSRF", csrf)
	reqGz.AddCookie(cookie)
	recGz := httptest.NewRecorder()
	api(recGz, reqGz)
	if recGz.Code != 200 || recGz.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("expected gzip /api/list, got code=%d enc=%q", recGz.Code, recGz.Header().Get("Content-Encoding"))
	}
	zr, err := gzip.NewReader(recGz.Body)
	if err != nil {
		t.Fatalf("invalid gzip body: %v", err)
	}
	decomp, err := io.ReadAll(zr)
	zr.Close()
	if err != nil || !strings.Contains(string(decomp), "Gzip Post") {
		t.Fatalf("unexpected gunzipped body: %v len=%d", err, len(decomp))
	}

	// Request /api/list with Accept-Encoding: identity -> uncompressed
	reqPlain := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:55531/api/list", bytes.NewReader([]byte("{}")))
	reqPlain.Host = "127.0.0.1:55531"
	reqPlain.Header.Set("Origin", "http://127.0.0.1:55531")
	reqPlain.Header.Set("Content-Type", "application/json")
	reqPlain.Header.Set("Accept-Encoding", "identity")
	reqPlain.Header.Set("X-CSRF", csrf)
	reqPlain.AddCookie(cookie)
	recPlain := httptest.NewRecorder()
	api(recPlain, reqPlain)
	if recPlain.Code != 200 || recPlain.Header().Get("Content-Encoding") != "" {
		t.Fatalf("expected uncompressed /api/list, got code=%d enc=%q", recPlain.Code, recPlain.Header().Get("Content-Encoding"))
	}

	// Verify WAL mode and DB file permissions 0600
	var mode string
	if err := db.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil || strings.ToLower(mode) != "wal" {
		t.Fatalf("expected WAL journal_mode, got %q err=%v", mode, err)
	}
	for _, name := range []string{"wish.db", "wish.db-wal", "wish.db-shm"} {
		if info, err := os.Stat(filepath.Join(cfg.DataDir, name)); err == nil && info.Mode().Perm() != 0600 {
			t.Fatalf("expected %s mode 0600, got %o", name, info.Mode().Perm())
		}
	}

	// History pruning caps rows at 200
	for i := 0; i < 205; i++ {
		if err := recordHistory(db, "entry"); err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM history").Scan(&count); err != nil || count != 200 {
		t.Fatalf("expected history pruned to 200 rows, got %d err=%v", count, err)
	}
}

func TestUnicodeTagAddAndDelete(t *testing.T) {
	_, cleanup := setupTestEnv(t)
	defer cleanup()

	rec, out := apiCall(t, "login", map[string]string{"Password": "validpass123"}, nil, "", "")
	if rec.Code != 200 {
		t.Fatalf("login failed: %d %v", rec.Code, out)
	}
	cookie := rec.Result().Cookies()[0]
	csrf := out["token"].(string)

	for _, tag := range []string{"CAFÉ", "Über"} {
		rec, res := apiCall(t, "tags/add", map[string]string{"Tag": tag}, cookie, csrf, "")
		if rec.Code != 200 || res["tag"] != tag {
			t.Fatalf("add %q failed: %d %v", tag, rec.Code, res)
		}
	}
	for _, del := range []string{"café", "über"} {
		rec, res := apiCall(t, "tags/delete", map[string]string{"Tag": del}, cookie, csrf, "")
		if rec.Code != 200 {
			t.Fatalf("delete %q failed: %d %v", del, rec.Code, res)
		}
	}
	remaining, err := savedTags()
	if err != nil {
		t.Fatal(err)
	}
	if len(remaining) != 0 {
		t.Fatalf("expected unicode tags deleted from SQLite, remaining=%v", remaining)
	}
}

func TestPreviewDoesNotBlockConcurrentList(t *testing.T) {
	tmp, cleanup := setupTestEnv(t)
	defer cleanup()

	slowHugo := filepath.Join(tmp, "slow-hugo")
	script := `#!/bin/sh
sleep 0.35
mkdir -p public/p/1
printf '<html><body>preview ok</body></html>' > public/p/1/index.html
`
	if err := os.WriteFile(slowHugo, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	cfg.HugoBinary = slowHugo

	post := "+++\ntitle = \"Concurrent\"\nurl = \"/p/1/\"\ndate = \"2025-12-01T10:00:00Z\"\n+++\nBody\n"
	if err := os.WriteFile("site/content/blog/c.md", []byte(post), 0644); err != nil {
		t.Fatal(err)
	}

	rec, out := apiCall(t, "login", map[string]string{"Password": "validpass123"}, nil, "", "")
	if rec.Code != 200 {
		t.Fatalf("login failed: %d %v", rec.Code, out)
	}
	cookie := rec.Result().Cookies()[0]
	csrf := out["token"].(string)

	previewDone := make(chan int, 1)
	go func() {
		p := Post{File: "c.md", Text: post, Base: digest([]byte(post))}
		r, _ := apiCall(t, "preview", p, cookie, csrf, digest([]byte(post)))
		previewDone <- r.Code
	}()

	time.Sleep(80 * time.Millisecond)
	start := time.Now()
	listRec, _ := apiCall(t, "list", map[string]any{}, cookie, csrf, "")
	elapsed := time.Since(start)
	if listRec.Code != 200 {
		t.Fatalf("concurrent list failed: %d", listRec.Code)
	}
	if elapsed >= 220*time.Millisecond {
		t.Fatalf("expected /api/list not blocked by slow preview, took %v", elapsed)
	}
	if code := <-previewDone; code != 200 {
		t.Fatalf("preview failed with code %d", code)
	}
}

func TestHealthHeadSemaphoresAndMDCache(t *testing.T) {
	tmp, cleanup := setupTestEnv(t)
	defer cleanup()

	// 1. /api/health supports GET, HEAD (empty body), POST, rejects PUT
	reqHead := httptest.NewRequest(http.MethodHead, "http://127.0.0.1:55531/api/health", nil)
	recHead := httptest.NewRecorder()
	api(recHead, reqHead)
	if recHead.Code != http.StatusOK || recHead.Body.Len() != 0 {
		t.Fatalf("expected 200 empty body for HEAD /api/health, got %d len=%d", recHead.Code, recHead.Body.Len())
	}
	reqPut := httptest.NewRequest(http.MethodPut, "http://127.0.0.1:55531/api/health", nil)
	recPut := httptest.NewRecorder()
	api(recPut, reqPut)
	if recPut.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for PUT /api/health, got %d", recPut.Code)
	}

	// 2. mdCache hit and invalidation on overwrite
	postPath := filepath.Join(cfg.SiteDir, "content/blog/cache.md")
	v1 := "+++\ntitle = \"Cache V1\"\nurl = \"/p/1/\"\ndate = \"2025-12-01T10:00:00Z\"\n+++\nOne\n"
	if err := atomicWriteFile(postPath, []byte(v1), 0644); err != nil {
		t.Fatal(err)
	}
	c1, err := readCachedMD(postPath)
	if err != nil || c1.title != "Cache V1" {
		t.Fatalf("readCachedMD v1 failed: %+v err=%v", c1, err)
	}
	c1Hit, err := readCachedMD(postPath)
	if err != nil || c1Hit.digest != c1.digest || c1Hit.title != "Cache V1" {
		t.Fatalf("readCachedMD cache hit mismatch: %+v err=%v", c1Hit, err)
	}
	v2 := "+++\ntitle = \"Cache V2\"\nurl = \"/p/1/\"\ndate = \"2025-12-01T10:00:00Z\"\n+++\nTwo\n"
	if err := atomicWriteFile(postPath, []byte(v2), 0644); err != nil {
		t.Fatal(err)
	}
	c2, err := readCachedMD(postPath)
	if err != nil || c2.title != "Cache V2" || c2.digest == c1.digest {
		t.Fatalf("expected cache invalidated after atomicWriteFile, got %+v err=%v", c2, err)
	}

	// 3. loginSem rejects concurrent overflow with 429
	loginSem <- struct{}{}
	loginSem <- struct{}{}
	recLogin429, _ := apiCall(t, "login", map[string]string{"Password": "validpass123"}, nil, "", "")
	<-loginSem
	<-loginSem
	if recLogin429.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 when loginSem full, got %d", recLogin429.Code)
	}

	// Normal login works once drained
	rec, out := apiCall(t, "login", map[string]string{"Password": "validpass123"}, nil, "", "")
	if rec.Code != 200 {
		t.Fatalf("login failed: %d %v", rec.Code, out)
	}
	cookie := rec.Result().Cookies()[0]
	csrf := out["token"].(string)

	// 4. previewSem caps concurrent previews at 2 while /api/list stays responsive
	slowHugo := filepath.Join(tmp, "slow-hugo-sem")
	script := `#!/bin/sh
sleep 0.35
mkdir -p public/p/1
printf '<html><body>preview ok</body></html>' > public/p/1/index.html
`
	if err := os.WriteFile(slowHugo, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	cfg.HugoBinary = slowHugo

	done := make(chan int, 2)
	for i := 0; i < 2; i++ {
		go func() {
			p := Post{File: "cache.md", Text: v2, Base: digest([]byte(v2))}
			r, _ := apiCall(t, "preview", p, cookie, csrf, digest([]byte(v2)))
			done <- r.Code
		}()
	}
	time.Sleep(80 * time.Millisecond)
	p3 := Post{File: "cache.md", Text: v2, Base: digest([]byte(v2))}
	r3, _ := apiCall(t, "preview", p3, cookie, csrf, digest([]byte(v2)))
	if r3.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 for 3rd concurrent preview, got %d", r3.Code)
	}
	listRec, _ := apiCall(t, "list", map[string]any{}, cookie, csrf, "")
	if listRec.Code != 200 {
		t.Fatalf("expected /api/list 200 while previews running, got %d", listRec.Code)
	}
	for i := 0; i < 2; i++ {
		if code := <-done; code != 200 {
			t.Fatalf("preview %d failed with code %d", i, code)
		}
	}
}
