package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testAuthedSession(t *testing.T) (*http.Cookie, string) {
	t.Helper()
	if _, err := db.Exec("INSERT OR REPLACE INTO admin VALUES(1, ?)", []byte("dummy-hash")); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	csrf, err := loginSession(rec, "")
	if err != nil {
		t.Fatal(err)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("expected session cookie")
	}
	return cookies[0], csrf
}

func postAPI(t *testing.T, path string, payload any, cookie *http.Cookie, csrf, rev string) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	if payload != nil {
		if err := json.NewEncoder(&body).Encode(payload); err != nil {
			t.Fatal(err)
		}
	} else {
		body.WriteString("{}")
	}
	req := httptest.NewRequest(http.MethodPost, path, &body)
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
	return rec
}

func TestDeleteDraftPublishedConflictAndRollback(t *testing.T) {
	tmp, cleanup := setupTestEnv(t)
	defer cleanup()
	cfg.HugoBinary = makeStubHugo(t, tmp)
	cookie, csrf := testAuthedSession(t)

	// 1. Draft-only deletion removes draft without touching releases
	draftText := "+++\ntitle = \"Draft Only\"\nurl = \"/p/10/\"\ndate = \"2025-12-01T10:00:00Z\"\ntags = []\ndraft = false\n+++\nDraft body\n"
	if _, err := db.Exec("INSERT INTO drafts VALUES(?,?,?)", "draft-only.md", draftText, digest(nil)); err != nil {
		t.Fatal(err)
	}
	rec := postAPI(t, "/api/delete", map[string]any{"File": "draft-only.md", "Base": digest(nil)}, cookie, csrf, digest([]byte(draftText)))
	if rec.Code != 200 {
		t.Fatalf("draft delete expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var cnt int
	_ = db.QueryRow("SELECT count(*) FROM drafts WHERE file='draft-only.md'").Scan(&cnt)
	if cnt != 0 {
		t.Fatalf("expected draft deleted, count=%d", cnt)
	}

	// 2. Publish an article, then verify stale revision returns 409
	pubText := "+++\ntitle = \"Published Post\"\nurl = \"/p/1/\"\ndate = \"2025-12-01T10:00:00Z\"\ntags = [\"Go\"]\ndraft = false\n+++\nLive body\n"
	p := Post{File: "live.md", Text: pubText, Base: digest(nil), Title: "Published Post", URL: "/p/1/"}
	if _, err := build(context.Background(), p, false); err != nil {
		t.Fatalf("publish failed: %v", err)
	}
	rec409 := postAPI(t, "/api/delete", map[string]any{"File": "live.md", "Base": digest([]byte(pubText))}, cookie, csrf, "wrong-rev")
	if rec409.Code != 409 {
		t.Fatalf("stale delete expected 409, got %d", rec409.Code)
	}

	// 3. Build failure during delete rolls back cleanly (file & current intact)
	currentLink := filepath.Join(cfg.ReleasesDir, "current")
	oldTarget, _ := os.Readlink(currentLink)
	failFlag := filepath.Join(cfg.SiteDir, "fail.flag")
	_ = os.WriteFile(failFlag, []byte("fail"), 0644)
	recFail := postAPI(t, "/api/delete", map[string]any{"File": "live.md", "Base": digest([]byte(pubText))}, cookie, csrf, digest([]byte(pubText)))
	if recFail.Code != 422 {
		t.Fatalf("failed rebuild delete expected 422, got %d: %s", recFail.Code, recFail.Body.String())
	}
	if _, err := os.Stat(filepath.Join(cfg.SiteDir, "content/blog/live.md")); err != nil {
		t.Fatalf("expected live.md preserved on rollback, got %v", err)
	}
	if cur, _ := os.Readlink(currentLink); cur != oldTarget {
		t.Fatalf("expected current unchanged (%s), got %s", oldTarget, cur)
	}
	_ = os.Remove(failFlag)

	// 4. Successful delete removes file, rebuilds without /p/1/, and logs history
	recDel := postAPI(t, "/api/delete", map[string]any{"File": "live.md", "Base": digest([]byte(pubText))}, cookie, csrf, digest([]byte(pubText)))
	if recDel.Code != 200 {
		t.Fatalf("published delete expected 200, got %d: %s", recDel.Code, recDel.Body.String())
	}
	if _, err := os.Stat(filepath.Join(cfg.SiteDir, "content/blog/live.md")); !os.IsNotExist(err) {
		t.Fatalf("expected live.md removed, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(currentLink, "p/1/index.html")); !os.IsNotExist(err) {
		t.Fatalf("expected /p/1/index.html removed from rebuilt release, err=%v", err)
	}
	hist, err := loadHistory()
	if err != nil || len(hist) == 0 || !strings.Contains(hist[0], "已删除") {
		t.Fatalf("expected delete history entry, got %v err=%v", hist, err)
	}
}

func TestTagRenameMergeCaseAndRollback(t *testing.T) {
	tmp, cleanup := setupTestEnv(t)
	defer cleanup()
	cfg.HugoBinary = makeStubHugo(t, tmp)
	cookie, csrf := testAuthedSession(t)

	md1 := "+++\ntitle = \"One\"\nurl = \"/p/1/\"\ndate = \"2025-12-01T10:00:00Z\"\ntags = [\"Alpha\", \"Beta\"]\ndraft = false\n+++\nOne\n"
	md2 := "---\ntitle: \"Two\"\nurl: /p/2/\ndate: \"2025-12-02T10:00:00Z\"\ntags: [alpha]\ndraft: false\n---\nTwo\n"
	if err := os.WriteFile(filepath.Join(cfg.SiteDir, "content/blog/one.md"), []byte(md1), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.SiteDir, "content/blog/two.md"), []byte(md2), 0644); err != nil {
		t.Fatal(err)
	}
	_, _ = db.Exec("INSERT OR IGNORE INTO tags(name) VALUES(?)", "Alpha")
	_, _ = db.Exec("INSERT OR IGNORE INTO tags(name) VALUES(?)", "Beta")
	// Add draft with old tag
	draftMD := "+++\ntitle = \"Draft\"\nurl = \"/p/3/\"\ndate = \"2025-12-03T10:00:00Z\"\ntags = [\"Alpha\"]\ndraft = false\n+++\nDraft\n"
	_, _ = db.Exec("INSERT INTO drafts VALUES(?,?,?)", "three.md", draftMD, digest(nil))

	// Rollback on Hugo failure
	failFlag := filepath.Join(cfg.SiteDir, "fail.flag")
	_ = os.WriteFile(failFlag, []byte("fail"), 0644)
	recFail := postAPI(t, "/api/tags/rename", map[string]any{"Tag": "Alpha", "NewTag": "Gamma"}, cookie, csrf, "")
	if recFail.Code != 422 {
		t.Fatalf("expected 422 on build failure, got %d: %s", recFail.Code, recFail.Body.String())
	}
	if b, _ := os.ReadFile(filepath.Join(cfg.SiteDir, "content/blog/one.md")); !strings.Contains(string(b), "Alpha") {
		t.Fatalf("expected one.md untouched on failure: %s", string(b))
	}
	_ = os.Remove(failFlag)

	// Merge Alpha -> Beta (deduplicates one.md to ["Beta"], updates two.md and draft)
	recMerge := postAPI(t, "/api/tags/rename", map[string]any{"Tag": "Alpha", "NewTag": "Beta"}, cookie, csrf, "")
	if recMerge.Code != 200 {
		t.Fatalf("merge rename expected 200, got %d: %s", recMerge.Code, recMerge.Body.String())
	}
	var out struct {
		Tags    []string `json:"tags"`
		Updated int      `json:"updated"`
	}
	if err := json.Unmarshal(recMerge.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Updated != 3 {
		t.Fatalf("expected 3 updated items (2 disk + 1 draft), got %d", out.Updated)
	}
	if b, _ := os.ReadFile(filepath.Join(cfg.SiteDir, "content/blog/one.md")); !strings.Contains(string(b), `["Beta"]`) {
		t.Fatalf("expected deduplicated Beta in one.md, got %s", string(b))
	}
	if b, _ := os.ReadFile(filepath.Join(cfg.SiteDir, "content/blog/two.md")); !strings.Contains(string(b), `["Beta"]`) {
		t.Fatalf("expected Beta in two.md, got %s", string(b))
	}
	var draftAfter string
	_ = db.QueryRow("SELECT body FROM drafts WHERE file='three.md'").Scan(&draftAfter)
	if !strings.Contains(draftAfter, `["Beta"]`) {
		t.Fatalf("expected Beta in draft, got %s", draftAfter)
	}

	// Case-only rename Beta -> BETA
	recCase := postAPI(t, "/api/tags/rename", map[string]any{"Tag": "Beta", "NewTag": "BETA"}, cookie, csrf, "")
	if recCase.Code != 200 {
		t.Fatalf("case rename expected 200, got %d: %s", recCase.Code, recCase.Body.String())
	}
	if b, _ := os.ReadFile(filepath.Join(cfg.SiteDir, "content/blog/one.md")); !strings.Contains(string(b), `["BETA"]`) {
		t.Fatalf("expected BETA in one.md after case rename, got %s", string(b))
	}
}

func makeMultipartUpload(t *testing.T, filename string, content []byte, cookie *http.Cookie, csrf string) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/upload", &buf)
	req.Host = "127.0.0.1:55531"
	req.Header.Set("Origin", "http://127.0.0.1:55531")
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if csrf != "" {
		req.Header.Set("X-CSRF", csrf)
	}
	return req
}

func TestImageUploadAndAuthenticatedServing(t *testing.T) {
	_, cleanup := setupTestEnv(t)
	defer cleanup()
	cookie, csrf := testAuthedSession(t)

	// Minimal valid PNG header bytes
	pngBytes := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 13, 'I', 'H', 'D', 'R'}

	// Unauthenticated upload rejected 401
	recUnauth := httptest.NewRecorder()
	api(recUnauth, makeMultipartUpload(t, "pic.png", pngBytes, nil, ""))
	if recUnauth.Code != 401 {
		t.Fatalf("unauth upload expected 401, got %d", recUnauth.Code)
	}

	// Bad Host rejected 403
	badHostReq := makeMultipartUpload(t, "pic.png", pngBytes, cookie, csrf)
	badHostReq.Host = "evil.example"
	badHostReq.Header.Set("Origin", "http://evil.example")
	recHost := httptest.NewRecorder()
	api(recHost, badHostReq)
	if recHost.Code != 403 {
		t.Fatalf("bad host upload expected 403, got %d", recHost.Code)
	}

	// SVG rejected 400
	recSVG := httptest.NewRecorder()
	api(recSVG, makeMultipartUpload(t, "x.svg", []byte("<svg></svg>"), cookie, csrf))
	if recSVG.Code != 400 {
		t.Fatalf("svg upload expected 400, got %d", recSVG.Code)
	}

	// Fake PNG extension rejected 400
	recFake := httptest.NewRecorder()
	api(recFake, makeMultipartUpload(t, "fake.png", []byte("not a png"), cookie, csrf))
	if recFake.Code != 400 {
		t.Fatalf("fake png expected 400, got %d", recFake.Code)
	}

	// Oversized file rejected 413
	big := append(append([]byte{}, pngBytes...), make([]byte, maxUploadBytes)...)
	recBig := httptest.NewRecorder()
	api(recBig, makeMultipartUpload(t, "big.png", big, cookie, csrf))
	if recBig.Code != 413 {
		t.Fatalf("oversized upload expected 413, got %d", recBig.Code)
	}

	// Valid PNG upload succeeds with 0644 file / 0755 dir
	recOK := httptest.NewRecorder()
	api(recOK, makeMultipartUpload(t, "hello [world](1).png", pngBytes, cookie, csrf))
	if recOK.Code != 200 {
		t.Fatalf("valid upload expected 200, got %d: %s", recOK.Code, recOK.Body.String())
	}
	var up struct {
		URL string `json:"url"`
		Alt string `json:"alt"`
	}
	if err := json.Unmarshal(recOK.Body.Bytes(), &up); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(up.URL, "/images/") || !strings.HasSuffix(up.URL, ".png") {
		t.Fatalf("unexpected upload url: %q", up.URL)
	}
	if strings.ContainsAny(up.Alt, "[]()") {
		t.Fatalf("alt not sanitized: %q", up.Alt)
	}
	diskImg := filepath.Join(cfg.SiteDir, "static", filepath.FromSlash(strings.TrimPrefix(up.URL, "/")))
	info, err := os.Stat(diskImg)
	if err != nil || info.Mode().Perm() != 0644 {
		t.Fatalf("expected 0644 image file, got %v err=%v", info.Mode().Perm(), err)
	}

	// Unauthenticated GET /images/... -> 401
	reqNoAuth := httptest.NewRequest(http.MethodGet, up.URL, nil)
	recNoAuth := httptest.NewRecorder()
	serveSiteImages(recNoAuth, reqNoAuth)
	if recNoAuth.Code != 401 {
		t.Fatalf("unauth image get expected 401, got %d", recNoAuth.Code)
	}

	// Authenticated GET /images/... -> 200 PNG
	reqGet := httptest.NewRequest(http.MethodGet, up.URL, nil)
	reqGet.AddCookie(cookie)
	recGet := httptest.NewRecorder()
	serveSiteImages(recGet, reqGet)
	if recGet.Code != 200 || recGet.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("auth image get failed: %d ct=%q", recGet.Code, recGet.Header().Get("Content-Type"))
	}
	bodyBytes, _ := io.ReadAll(recGet.Result().Body)
	if !bytes.Equal(bodyBytes, pngBytes) {
		t.Fatal("served image bytes mismatch")
	}

	// Authenticated HEAD /images/... -> 200 empty body
	reqHead := httptest.NewRequest(http.MethodHead, up.URL, nil)
	reqHead.AddCookie(cookie)
	recHead := httptest.NewRecorder()
	serveSiteImages(recHead, reqHead)
	if recHead.Code != 200 || recHead.Body.Len() != 0 {
		t.Fatalf("image HEAD failed: %d len=%d", recHead.Code, recHead.Body.Len())
	}

	// Range request -> 206 partial content
	reqRange := httptest.NewRequest(http.MethodGet, up.URL, nil)
	reqRange.AddCookie(cookie)
	reqRange.Header.Set("Range", "bytes=0-3")
	recRange := httptest.NewRecorder()
	serveSiteImages(recRange, reqRange)
	if recRange.Code != http.StatusPartialContent || !bytes.Equal(recRange.Body.Bytes(), pngBytes[:4]) {
		t.Fatalf("image range failed: %d body=%v", recRange.Code, recRange.Body.Bytes())
	}

	// Conditional request -> 304
	lastMod := recGet.Header().Get("Last-Modified")
	if lastMod == "" {
		t.Fatal("expected Last-Modified header on image")
	}
	reqCond := httptest.NewRequest(http.MethodGet, up.URL, nil)
	reqCond.AddCookie(cookie)
	reqCond.Header.Set("If-Modified-Since", lastMod)
	recCond := httptest.NewRecorder()
	serveSiteImages(recCond, reqCond)
	if recCond.Code != http.StatusNotModified {
		t.Fatalf("image conditional get expected 304, got %d", recCond.Code)
	}

	// Serving must not wait on the global mu (held during long Hugo builds).
	mu.Lock()
	done := make(chan int, 1)
	go func() {
		req := httptest.NewRequest(http.MethodGet, up.URL, nil)
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		serveSiteImages(rec, req)
		done <- rec.Code
	}()
	select {
	case code := <-done:
		mu.Unlock()
		if code != 200 {
			t.Fatalf("image get while mu held expected 200, got %d", code)
		}
	case <-time.After(3 * time.Second):
		mu.Unlock()
		t.Fatal("image serving blocked on global mu")
	}

	// Symlink escape inside static/images rejected
	outside := filepath.Join(t.TempDir(), "secret.png")
	_ = os.WriteFile(outside, pngBytes, 0644)
	escapeLink := filepath.Join(cfg.SiteDir, "static", "images", "escape.png")
	if err := os.Symlink(outside, escapeLink); err != nil {
		t.Fatal(err)
	}
	reqEsc := httptest.NewRequest(http.MethodGet, "/images/escape.png", nil)
	reqEsc.AddCookie(cookie)
	recEsc := httptest.NewRecorder()
	serveSiteImages(recEsc, reqEsc)
	if recEsc.Code != 404 {
		t.Fatalf("symlink escape image expected 404, got %d", recEsc.Code)
	}
}

func TestReleasesListAndRollback(t *testing.T) {
	tmp, cleanup := setupTestEnv(t)
	defer cleanup()
	cfg.HugoBinary = makeStubHugo(t, tmp)
	cookie, csrf := testAuthedSession(t)

	v1 := "+++\ntitle = \"R1\"\nurl = \"/p/1/\"\ndate = \"2025-12-01T10:00:00Z\"\ndraft = false\n+++\nBODY_V1\n"
	curText := v1
	base := digest(nil)
	for _, label := range []string{"BODY_V1", "BODY_V2", "BODY_V3"} {
		txt := strings.ReplaceAll(v1, "BODY_V1", label)
		if _, err := build(context.Background(), Post{File: "r.md", Text: txt, Base: base, Title: label, URL: "/p/1/"}, false); err != nil {
			t.Fatalf("build %s failed: %v", label, err)
		}
		curText = txt
		base = digest([]byte(curText))
	}

	// List returns 3 newest-first, index 0 is current
	recList := postAPI(t, "/api/releases", nil, cookie, csrf, "")
	if recList.Code != 200 {
		t.Fatalf("releases list expected 200, got %d", recList.Code)
	}
	var rels []ReleaseInfo
	if err := json.Unmarshal(recList.Body.Bytes(), &rels); err != nil {
		t.Fatal(err)
	}
	if len(rels) != 3 || !rels[0].Current || rels[1].Current || rels[2].Current {
		t.Fatalf("unexpected releases list: %+v", rels)
	}

	// Traversal name rejected 400
	recBad := postAPI(t, "/api/rollback", map[string]any{"Release": "../etc"}, cookie, csrf, "")
	if recBad.Code != 400 {
		t.Fatalf("traversal rollback expected 400, got %d", recBad.Code)
	}

	// Rolling back to current rejected 400
	recSame := postAPI(t, "/api/rollback", map[string]any{"Release": rels[0].Name}, cookie, csrf, "")
	if recSame.Code != 400 {
		t.Fatalf("same-release rollback expected 400, got %d", recSame.Code)
	}

	// Rollback to oldest keeps all 3 releases intact
	target := rels[2].Name
	recRB := postAPI(t, "/api/rollback", map[string]any{"Release": target}, cookie, csrf, "")
	if recRB.Code != 200 {
		t.Fatalf("rollback expected 200, got %d: %s", recRB.Code, recRB.Body.String())
	}
	page, err := os.ReadFile(filepath.Join(cfg.ReleasesDir, "current", "p/1/index.html"))
	if err != nil || !strings.Contains(string(page), "BODY_V1") {
		t.Fatalf("expected rolled back page BODY_V1, got %q err=%v", string(page), err)
	}
	afterList, _ := listReleaseInfos(cfg.ReleasesDir)
	if len(afterList) != 3 {
		t.Fatalf("expected all 3 releases retained after rollback, got %d", len(afterList))
	}
}
