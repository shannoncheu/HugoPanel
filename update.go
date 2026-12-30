package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// buildVersion 在镜像构建时通过 -ldflags "-X main.buildVersion=<commit sha>" 写入；本地开发为 "dev"。
var buildVersion = "dev"

// githubAPI 可在测试中替换为本地 httptest 服务地址。
var githubAPI = "https://api.github.com"

var (
	fullSHA       = regexp.MustCompile(`^[0-9a-f]{40}$`)
	updateIDRe    = regexp.MustCompile(`^[A-Za-z0-9]{8,64}$`)
	updateRepoRe  = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}/[A-Za-z0-9_.-]{1,100}$`)
	updateStates  = map[string]bool{"queued": true, "pulling": true, "starting": true, "success": true, "failed": true, "rolledback": true}
	updateClient  = &http.Client{Timeout: 8 * time.Second}
	updateFetchMu sync.Mutex // 串行化 GitHub 请求，同时保护下方缓存
	updateCache   updateCheckCache
)

const (
	updateCacheTTL      = 10 * time.Minute
	updateErrorTTL      = time.Minute
	updateForceInterval = 30 * time.Second
	updateQueueTimeout  = 20 * time.Second // 请求文件超过该时间仍未被宿主机助手取走，视为助手无响应
	updateActiveTimeout = 15 * time.Minute // 进行中状态超过该时间视为失效，允许重新发起
)

type updateCommit struct {
	SHA   string `json:"sha"`
	Short string `json:"short"`
	Title string `json:"title"`
	Date  string `json:"date"`
}

type updateCheckCache struct {
	latest     *updateCommit
	runURL     string
	commits    []updateCommit
	compareKey string
	behind     int
	relation   string
	err        string
	fetchedAt  time.Time
	forcedAt   time.Time
}

type updateTask struct {
	ID      string `json:"id,omitempty"`
	State   string `json:"state"`
	Target  string `json:"target,omitempty"`
	From    string `json:"from,omitempty"`
	Message string `json:"message,omitempty"`
	Time    int64  `json:"time,omitempty"`
	Stale   bool   `json:"stale,omitempty"`
}

func updateRepo() string {
	v, ok := os.LookupEnv("UPDATE_REPO")
	if !ok {
		return "shannoncheu/HugoPanel"
	}
	v = strings.TrimSpace(v)
	if v == "" || !updateRepoRe.MatchString(v) {
		return ""
	}
	return v
}

func updateDir() string {
	return filepath.Join(filepath.Dir(cfg.DataDir), "update")
}

func shortSHA(s string) string {
	if len(s) > 7 {
		return s[:7]
	}
	return s
}

func firstLine(s string, max int) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > max {
		r := []rune(s)
		s = string(r[:max]) + "…"
	}
	return s
}

func githubGET(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, githubAPI+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "HugoPanel/"+shortSHA(buildVersion))
	resp, err := updateClient.Do(req)
	if err != nil {
		return fmt.Errorf("无法连接 GitHub")
	}
	defer resp.Body.Close()
	body := io.LimitReader(resp.Body, 4<<20)
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests {
		return fmt.Errorf("GitHub 请求过于频繁，请稍后再试")
	}
	if resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("GitHub 上找不到该仓库或版本")
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GitHub 返回 HTTP %d", resp.StatusCode)
	}
	if err := json.NewDecoder(body).Decode(out); err != nil {
		return fmt.Errorf("GitHub 返回了无法解析的数据")
	}
	return nil
}

// refreshUpdateCache 拉取最近一次构建成功的 main 提交（确保镜像已发布），并对比当前版本。
// 调用方需持有 updateFetchMu。
func refreshUpdateCache(ctx context.Context, repo string) {
	var runs struct {
		WorkflowRuns []struct {
			HeadSHA    string `json:"head_sha"`
			HTMLURL    string `json:"html_url"`
			UpdatedAt  string `json:"updated_at"`
			HeadCommit struct {
				Message   string `json:"message"`
				Timestamp string `json:"timestamp"`
			} `json:"head_commit"`
		} `json:"workflow_runs"`
	}
	path := "/repos/" + repo + "/actions/workflows/image.yml/runs?branch=main&status=success&event=push&per_page=1"
	updateCache.fetchedAt = time.Now()
	if err := githubGET(ctx, path, &runs); err != nil {
		updateCache.err = err.Error()
		return
	}
	if len(runs.WorkflowRuns) == 0 || !fullSHA.MatchString(runs.WorkflowRuns[0].HeadSHA) {
		updateCache.err = "还没有可用的发布版本"
		return
	}
	run := runs.WorkflowRuns[0]
	date := run.HeadCommit.Timestamp
	if date == "" {
		date = run.UpdatedAt
	}
	updateCache.latest = &updateCommit{SHA: run.HeadSHA, Short: shortSHA(run.HeadSHA), Title: firstLine(run.HeadCommit.Message, 120), Date: date}
	if strings.HasPrefix(run.HTMLURL, "https://github.com/") {
		updateCache.runURL = run.HTMLURL
	} else {
		updateCache.runURL = ""
	}
	updateCache.err = ""

	cur := buildVersion
	if !fullSHA.MatchString(cur) {
		updateCache.relation, updateCache.behind, updateCache.commits, updateCache.compareKey = "", 0, nil, ""
		return
	}
	if cur == run.HeadSHA {
		updateCache.relation, updateCache.behind, updateCache.commits, updateCache.compareKey = "identical", 0, nil, cur+"..."+cur
		return
	}
	key := cur + "..." + run.HeadSHA
	if updateCache.compareKey == key {
		return
	}
	var cmp struct {
		Status   string `json:"status"`
		AheadBy  int    `json:"ahead_by"`
		BehindBy int    `json:"behind_by"`
		Commits  []struct {
			SHA    string `json:"sha"`
			Commit struct {
				Message string `json:"message"`
				Author  struct {
					Date string `json:"date"`
				} `json:"author"`
			} `json:"commit"`
		} `json:"commits"`
	}
	if err := githubGET(ctx, "/repos/"+repo+"/compare/"+key, &cmp); err != nil {
		// 对比失败不影响更新本身，只是不展示更新内容。
		updateCache.relation, updateCache.behind, updateCache.commits, updateCache.compareKey = "unknown", 0, nil, ""
		return
	}
	commits := make([]updateCommit, 0, len(cmp.Commits))
	for i := len(cmp.Commits) - 1; i >= 0 && len(commits) < 30; i-- {
		c := cmp.Commits[i]
		if !fullSHA.MatchString(c.SHA) {
			continue
		}
		commits = append(commits, updateCommit{SHA: c.SHA, Short: shortSHA(c.SHA), Title: firstLine(c.Commit.Message, 120), Date: c.Commit.Author.Date})
	}
	updateCache.relation = cmp.Status
	updateCache.behind = cmp.AheadBy
	updateCache.commits = commits
	updateCache.compareKey = key
}

func readUpdateFile(path string, limit int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("not a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, limit))
}

func updateAgentInstalled() bool {
	info, err := os.Lstat(filepath.Join(updateDir(), "agent.json"))
	return err == nil && info.Mode().IsRegular()
}

// currentUpdateTask 汇总请求文件与宿主机助手写入的 status.json。
func currentUpdateTask(now time.Time) *updateTask {
	dir := updateDir()
	if b, err := readUpdateFile(filepath.Join(dir, "request"), 256); err == nil {
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		t := &updateTask{State: "queued"}
		if len(lines) >= 1 && fullSHA.MatchString(strings.TrimSpace(lines[0])) {
			t.Target = strings.TrimSpace(lines[0])
		}
		if len(lines) >= 2 && updateIDRe.MatchString(strings.TrimSpace(lines[1])) {
			t.ID = strings.TrimSpace(lines[1])
		}
		if info, err := os.Lstat(filepath.Join(dir, "request")); err == nil {
			t.Time = info.ModTime().Unix()
			t.Stale = now.Sub(info.ModTime()) > updateQueueTimeout
		}
		return t
	}
	b, err := readUpdateFile(filepath.Join(dir, "status.json"), 4096)
	if err != nil {
		return nil
	}
	var raw updateTask
	if json.Unmarshal(b, &raw) != nil || !updateStates[raw.State] {
		return nil
	}
	t := &updateTask{State: raw.State, Time: raw.Time, Message: firstLine(raw.Message, 200)}
	if updateIDRe.MatchString(raw.ID) {
		t.ID = raw.ID
	}
	if fullSHA.MatchString(raw.Target) {
		t.Target = raw.Target
	}
	if fullSHA.MatchString(raw.From) {
		t.From = raw.From
	}
	if (t.State == "queued" || t.State == "pulling" || t.State == "starting") && raw.Time > 0 && now.Sub(time.Unix(raw.Time, 0)) > updateActiveTimeout {
		t.Stale = true
	}
	return t
}

func updateTaskActive(t *updateTask) bool {
	if t == nil || t.Stale {
		return false
	}
	return t.State == "queued" || t.State == "pulling" || t.State == "starting"
}

func updateSnapshot(repo string) map[string]any {
	res := map[string]any{
		"current":      buildVersion,
		"currentShort": shortSHA(buildVersion),
		"dev":          !fullSHA.MatchString(buildVersion),
		"enabled":      repo != "",
		"repo":         repo,
		"agent":        updateAgentInstalled(),
		"task":         currentUpdateTask(time.Now()),
	}
	return res
}

func updateCheckResult(repo string) map[string]any {
	res := updateSnapshot(repo)
	c := updateCache
	if !c.fetchedAt.IsZero() {
		res["checkedAt"] = c.fetchedAt.Unix()
	}
	if c.err != "" {
		res["error"] = c.err
	}
	state := "unknown"
	if c.latest != nil {
		res["latest"] = c.latest
		res["runURL"] = c.runURL
		switch {
		case !fullSHA.MatchString(buildVersion):
			state = "dev"
		case buildVersion == c.latest.SHA || c.relation == "identical":
			state = "uptodate"
		case c.relation == "behind":
			state = "ahead"
		default:
			state = "available"
			res["behind"] = c.behind
			res["commits"] = c.commits
		}
	}
	res["state"] = state
	return res
}

func requireUpdateAuth(w http.ResponseWriter, r *http.Request) bool {
	bad := func(status int, s string) { writeJSON(w, r, status, map[string]string{"error": s}) }
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		bad(http.StatusMethodNotAllowed, "不允许的请求方法")
		return false
	}
	if err := verifyRequest(r, cfg); err != nil {
		bad(http.StatusForbidden, err.Error())
		return false
	}
	var hash []byte
	dbErr := db.QueryRow("SELECT hash FROM admin WHERE id=1").Scan(&hash)
	setup := dbErr == sql.ErrNoRows
	if dbErr != nil && !setup {
		bad(http.StatusInternalServerError, "数据库错误")
		return false
	}
	_, csrf, err := sessionFor(r)
	if err != nil {
		bad(http.StatusInternalServerError, "读取会话失败")
		return false
	}
	if setup || csrf == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-CSRF")), []byte(csrf)) != 1 {
		bad(http.StatusUnauthorized, "请重新登录")
		return false
	}
	return true
}

// handleUpdate 处理 /api/update/*。不持有全局 mu：GitHub 请求可能耗时数秒，不能阻塞编辑与发布。
func handleUpdate(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	reply := func(v any) { writeJSON(w, r, http.StatusOK, v) }
	bad := func(status int, s string) { writeJSON(w, r, status, map[string]string{"error": s}) }
	if !requireUpdateAuth(w, r) {
		return
	}
	var x struct {
		Force  bool
		Target string
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&x); err != nil && !errors.Is(err, io.EOF) {
		bad(http.StatusBadRequest, "请求无效")
		return
	}
	repo := updateRepo()

	switch r.URL.Path {
	case "/api/update/status":
		// 只读本地文件，供更新过程中高频轮询使用，不访问 GitHub。
		reply(updateSnapshot(repo))
	case "/api/update/check":
		if repo == "" {
			updateFetchMu.Lock()
			res := updateCheckResult(repo)
			updateFetchMu.Unlock()
			reply(res)
			return
		}
		updateFetchMu.Lock()
		now := time.Now()
		ttl := updateCacheTTL
		if updateCache.err != "" {
			ttl = updateErrorTTL
		}
		stale := updateCache.fetchedAt.IsZero() || now.Sub(updateCache.fetchedAt) > ttl
		if x.Force && now.Sub(updateCache.forcedAt) >= updateForceInterval {
			updateCache.forcedAt = now
			stale = true
		}
		if stale {
			ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
			refreshUpdateCache(ctx, repo)
			cancel()
		}
		res := updateCheckResult(repo)
		updateFetchMu.Unlock()
		reply(res)
	case "/api/update/start":
		if repo == "" {
			bad(http.StatusBadRequest, "在线更新已关闭")
			return
		}
		if !fullSHA.MatchString(buildVersion) {
			bad(http.StatusBadRequest, "开发版本无法在线更新")
			return
		}
		if !fullSHA.MatchString(x.Target) {
			bad(http.StatusBadRequest, "目标版本无效")
			return
		}
		updateFetchMu.Lock()
		latest := updateCache.latest
		fresh := !updateCache.fetchedAt.IsZero() && time.Since(updateCache.fetchedAt) < 30*time.Minute
		updateFetchMu.Unlock()
		if latest == nil || !fresh || latest.SHA != x.Target {
			bad(http.StatusConflict, "版本信息已过期，请重新检查更新")
			return
		}
		if x.Target == buildVersion {
			bad(http.StatusConflict, "已经是最新版本")
			return
		}
		if !updateAgentInstalled() {
			bad(http.StatusPreconditionFailed, "服务器还没有安装更新助手")
			return
		}
		if t := currentUpdateTask(time.Now()); updateTaskActive(t) {
			bad(http.StatusConflict, "已有更新正在进行")
			return
		}
		// 构建或发布进行中时不提交更新，避免重启打断 Hugo 构建。
		if !mu.TryLock() {
			bad(http.StatusConflict, "正在构建或发布，请稍后再试")
			return
		}
		id := rand.Text()[:16]
		err := os.MkdirAll(updateDir(), 0755)
		if err == nil {
			err = atomicWriteFile(filepath.Join(updateDir(), "request"), []byte(x.Target+"\n"+id+"\n"), 0644)
		}
		mu.Unlock()
		if err != nil {
			bad(http.StatusInternalServerError, "写入更新请求失败")
			return
		}
		res := updateSnapshot(repo)
		res["id"] = id
		reply(res)
	case "/api/update/cancel":
		p := filepath.Join(updateDir(), "request")
		info, err := os.Lstat(p)
		if err != nil {
			bad(http.StatusConflict, "更新已经开始，无法取消")
			return
		}
		if !info.Mode().IsRegular() {
			bad(http.StatusConflict, "更新请求无效")
			return
		}
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			bad(http.StatusInternalServerError, "取消失败")
			return
		}
		reply(updateSnapshot(repo))
	default:
		bad(http.StatusNotFound, "无此接口")
	}
}
