package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	testOldSHA = "1111111111111111111111111111111111111111"
	testNewSHA = "2222222222222222222222222222222222222222"
)

type fakeGitHub struct {
	runs     atomic.Int32
	compares atomic.Int32
	latest   atomic.Value // string
	fail     atomic.Bool
}

func setupUpdateTest(t *testing.T) (*fakeGitHub, *http.Cookie, string) {
	t.Helper()
	_, cleanup := setupTestEnv(t)
	gh := &fakeGitHub{}
	gh.latest.Store(testNewSHA)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if gh.fail.Load() {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		latest := gh.latest.Load().(string)
		switch {
		case strings.HasPrefix(r.URL.Path, "/repos/o/r/actions/workflows/image.yml/runs"):
			gh.runs.Add(1)
			if r.URL.Query().Get("status") != "success" || r.URL.Query().Get("branch") != "main" {
				t.Errorf("unexpected runs query %s", r.URL.RawQuery)
			}
			json.NewEncoder(w).Encode(map[string]any{"workflow_runs": []any{map[string]any{
				"head_sha": latest, "html_url": "https://github.com/o/r/actions/runs/1",
				"head_commit": map[string]any{"message": "Add online update\n\nbody", "timestamp": "2026-12-30T00:00:00Z"},
			}}})
		case r.URL.Path == "/repos/o/r/compare/"+testOldSHA+"..."+latest:
			gh.compares.Add(1)
			json.NewEncoder(w).Encode(map[string]any{"status": "ahead", "ahead_by": 2, "commits": []any{
				map[string]any{"sha": "3333333333333333333333333333333333333333", "commit": map[string]any{"message": "first", "author": map[string]any{"date": "2026-12-29T00:00:00Z"}}},
				map[string]any{"sha": latest, "commit": map[string]any{"message": "second\nmore", "author": map[string]any{"date": "2026-12-30T00:00:00Z"}}},
			}})
		default:
			http.NotFound(w, r)
		}
	}))
	oldAPI, oldVersion := githubAPI, buildVersion
	githubAPI, buildVersion = srv.URL, testOldSHA
	updateCache = updateCheckCache{}
	t.Setenv("UPDATE_REPO", "o/r")
	t.Cleanup(func() {
		srv.Close()
		githubAPI, buildVersion = oldAPI, oldVersion
		updateCache = updateCheckCache{}
		cleanup()
	})
	cookie, csrf := testAuthedSession(t)
	return gh, cookie, csrf
}

func decodeUpdate(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("bad json %q: %v", rec.Body.String(), err)
	}
	return v
}

func installAgent(t *testing.T) {
	t.Helper()
	if err := os.MkdirAll(updateDir(), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(updateDir(), "agent.json"), []byte(`{"version":1}`), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateCheckCachesAndListsCommits(t *testing.T) {
	gh, cookie, csrf := setupUpdateTest(t)

	rec := postAPI(t, "/api/update/check", map[string]any{}, cookie, csrf, "")
	if rec.Code != 200 {
		t.Fatalf("check: %d %s", rec.Code, rec.Body.String())
	}
	v := decodeUpdate(t, rec)
	if v["state"] != "available" || v["behind"].(float64) != 2 {
		t.Fatalf("unexpected check result: %v", v)
	}
	commits := v["commits"].([]any)
	if len(commits) != 2 || commits[0].(map[string]any)["title"] != "second" {
		t.Fatalf("commits should be newest first with first line only: %v", commits)
	}
	if v["latest"].(map[string]any)["title"] != "Add online update" {
		t.Fatalf("latest title: %v", v["latest"])
	}

	// 缓存期内重复检查和强制检查（30 秒内）都不再访问 GitHub。
	postAPI(t, "/api/update/check", map[string]any{}, cookie, csrf, "")
	postAPI(t, "/api/update/check", map[string]any{"Force": true}, cookie, csrf, "")
	postAPI(t, "/api/update/check", map[string]any{"Force": true}, cookie, csrf, "")
	if gh.runs.Load() != 2 || gh.compares.Load() != 1 {
		t.Fatalf("expected 2 runs (1 + one forced) and 1 compare, got %d/%d", gh.runs.Load(), gh.compares.Load())
	}

	// status 只读本地文件
	postAPI(t, "/api/update/status", nil, cookie, csrf, "")
	if gh.runs.Load() != 2 {
		t.Fatal("status must not call GitHub")
	}

	buildVersion = testNewSHA
	updateCache.fetchedAt = time.Time{}
	if v := decodeUpdate(t, postAPI(t, "/api/update/check", nil, cookie, csrf, "")); v["state"] != "uptodate" {
		t.Fatalf("expected uptodate, got %v", v["state"])
	}

	buildVersion = "dev"
	updateCache.fetchedAt = time.Time{}
	if v := decodeUpdate(t, postAPI(t, "/api/update/check", nil, cookie, csrf, "")); v["state"] != "dev" || v["dev"] != true {
		t.Fatalf("expected dev, got %v", v)
	}
}

func TestUpdateCheckErrorAndDisabled(t *testing.T) {
	gh, cookie, csrf := setupUpdateTest(t)
	gh.fail.Store(true)
	v := decodeUpdate(t, postAPI(t, "/api/update/check", nil, cookie, csrf, ""))
	if v["state"] != "unknown" || !strings.Contains(v["error"].(string), "频繁") {
		t.Fatalf("expected friendly error, got %v", v)
	}

	t.Setenv("UPDATE_REPO", "")
	v = decodeUpdate(t, postAPI(t, "/api/update/check", nil, cookie, csrf, ""))
	if v["enabled"] != false {
		t.Fatalf("empty UPDATE_REPO must disable: %v", v)
	}
	if rec := postAPI(t, "/api/update/start", map[string]any{"Target": testNewSHA}, cookie, csrf, ""); rec.Code != 400 {
		t.Fatalf("start with disabled update: %d", rec.Code)
	}
}

func TestUpdateAuthRequired(t *testing.T) {
	_, cookie, _ := setupUpdateTest(t)
	if rec := postAPI(t, "/api/update/check", nil, cookie, "wrong", ""); rec.Code != 401 {
		t.Fatalf("bad csrf: %d", rec.Code)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/update/status", nil)
	req.Host = "127.0.0.1:55531"
	rec := httptest.NewRecorder()
	api(rec, req)
	if rec.Code != 405 {
		t.Fatalf("GET should be 405, got %d", rec.Code)
	}
	req = httptest.NewRequest(http.MethodPost, "/api/update/status", strings.NewReader("{}"))
	req.Host = "evil.example"
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	api(rec, req)
	if rec.Code != 403 {
		t.Fatalf("bad host should be 403, got %d", rec.Code)
	}
}

func TestUpdateStartValidationAndRequestFile(t *testing.T) {
	_, cookie, csrf := setupUpdateTest(t)
	start := func(target string) *httptest.ResponseRecorder {
		return postAPI(t, "/api/update/start", map[string]any{"Target": target}, cookie, csrf, "")
	}
	if rec := start("not-a-sha"); rec.Code != 400 {
		t.Fatalf("bad target: %d", rec.Code)
	}
	// 未检查过更新：版本信息视为过期
	if rec := start(testNewSHA); rec.Code != 409 {
		t.Fatalf("unchecked target: %d %s", rec.Code, rec.Body.String())
	}
	postAPI(t, "/api/update/check", nil, cookie, csrf, "")
	if rec := start("3333333333333333333333333333333333333333"); rec.Code != 409 {
		t.Fatalf("target must equal latest: %d", rec.Code)
	}
	if rec := start(testNewSHA); rec.Code != 412 {
		t.Fatalf("no agent should be 412, got %d", rec.Code)
	}
	installAgent(t)

	// 构建/发布持有全局锁时拒绝
	mu.Lock()
	rec := start(testNewSHA)
	mu.Unlock()
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), "构建") {
		t.Fatalf("busy panel: %d %s", rec.Code, rec.Body.String())
	}

	rec = start(testNewSHA)
	if rec.Code != 200 {
		t.Fatalf("start: %d %s", rec.Code, rec.Body.String())
	}
	v := decodeUpdate(t, rec)
	id, _ := v["id"].(string)
	b, err := os.ReadFile(filepath.Join(updateDir(), "request"))
	if err != nil || string(b) != testNewSHA+"\n"+id+"\n" || !updateIDRe.MatchString(id) {
		t.Fatalf("request file %q id %q err %v", b, id, err)
	}
	task := v["task"].(map[string]any)
	if task["state"] != "queued" || task["target"] != testNewSHA || task["id"] != id {
		t.Fatalf("task: %v", task)
	}
	if rec := start(testNewSHA); rec.Code != 409 {
		t.Fatalf("second start while queued: %d", rec.Code)
	}

	// 取消仍在排队的请求
	if rec := postAPI(t, "/api/update/cancel", nil, cookie, csrf, ""); rec.Code != 200 {
		t.Fatalf("cancel: %d", rec.Code)
	}
	if _, err := os.Stat(filepath.Join(updateDir(), "request")); !os.IsNotExist(err) {
		t.Fatal("request should be removed")
	}
	if rec := postAPI(t, "/api/update/cancel", nil, cookie, csrf, ""); rec.Code != 409 {
		t.Fatalf("cancel without request: %d", rec.Code)
	}

	buildVersion = "dev"
	if rec := start(testNewSHA); rec.Code != 400 {
		t.Fatalf("dev build start: %d", rec.Code)
	}
}

func TestUpdateTaskStatusParsing(t *testing.T) {
	_, cookie, csrf := setupUpdateTest(t)
	installAgent(t)
	statusPath := filepath.Join(updateDir(), "status.json")
	write := func(s string) {
		if err := os.WriteFile(statusPath, []byte(s), 0644); err != nil {
			t.Fatal(err)
		}
	}
	task := func() map[string]any {
		v := decodeUpdate(t, postAPI(t, "/api/update/status", nil, cookie, csrf, ""))
		m, _ := v["task"].(map[string]any)
		return m
	}
	now := time.Now().Unix()
	write(`{"id":"abcdefgh12345678","state":"pulling","target":"` + testNewSHA + `","from":"` + testOldSHA + `","message":"正在拉取新镜像","time":` + jsonInt(now) + `}`)
	if m := task(); m["state"] != "pulling" || m["target"] != testNewSHA || m["stale"] != nil {
		t.Fatalf("pulling: %v", m)
	}
	// 进行中的任务会阻止新的更新
	postAPI(t, "/api/update/check", nil, cookie, csrf, "")
	if rec := postAPI(t, "/api/update/start", map[string]any{"Target": testNewSHA}, cookie, csrf, ""); rec.Code != 409 {
		t.Fatalf("start during active task: %d", rec.Code)
	}
	// 超时的进行中状态视为失效
	write(`{"state":"starting","time":` + jsonInt(now-3600) + `}`)
	if m := task(); m["stale"] != true {
		t.Fatalf("expected stale: %v", m)
	}
	// 非法字段被丢弃
	write(`{"id":"../../x","state":"rolledback","target":"zzz","message":"新版本启动失败，已自动回滚到原版本\nsecond line"}`)
	if m := task(); m["state"] != "rolledback" || m["id"] != nil || m["target"] != nil || m["message"] != "新版本启动失败，已自动回滚到原版本" {
		t.Fatalf("sanitize: %v", m)
	}
	write(`{"state":"rm -rf"}`)
	if m := task(); m != nil {
		t.Fatalf("unknown state must be ignored: %v", m)
	}
	// 符号链接不被跟随
	os.Remove(statusPath)
	target := filepath.Join(t.TempDir(), "x.json")
	os.WriteFile(target, []byte(`{"state":"success"}`), 0644)
	if err := os.Symlink(target, statusPath); err != nil {
		t.Fatal(err)
	}
	if m := task(); m != nil {
		t.Fatalf("symlinked status must be ignored: %v", m)
	}
	// 长时间未被取走的请求标记为 stale
	req := filepath.Join(updateDir(), "request")
	os.WriteFile(req, []byte(testNewSHA+"\nabcdefgh12345678\n"), 0644)
	old := time.Now().Add(-time.Minute)
	os.Chtimes(req, old, old)
	if m := task(); m["state"] != "queued" || m["stale"] != true {
		t.Fatalf("stale request: %v", m)
	}
}

func jsonInt(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}
