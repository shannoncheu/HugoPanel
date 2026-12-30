package main

import (
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

const maxUploadBytes = 10 << 20

// uploadSem 限制同时处理的上传数量，单次上传峰值约占 2×10 MiB 内存。
var uploadSem = make(chan struct{}, 2)

func detectSafeImageExt(data []byte) (ext, mime string, ok bool) {
	if len(data) >= 8 &&
		data[0] == 0x89 && data[1] == 0x50 && data[2] == 0x4e && data[3] == 0x47 &&
		data[4] == 0x0d && data[5] == 0x0a && data[6] == 0x1a && data[7] == 0x0a {
		return ".png", "image/png", true
	}
	if len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff {
		return ".jpg", "image/jpeg", true
	}
	if len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a") {
		return ".gif", "image/gif", true
	}
	if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return ".webp", "image/webp", true
	}
	return "", "", false
}

func safeImageMime(ext string) (string, bool) {
	switch strings.ToLower(ext) {
	case ".png":
		return "image/png", true
	case ".jpg", ".jpeg":
		return "image/jpeg", true
	case ".gif":
		return "image/gif", true
	case ".webp":
		return "image/webp", true
	default:
		return "", false
	}
}

func sanitizeImageAlt(filename string) string {
	base := filepath.Base(strings.TrimSpace(filename))
	ext := filepath.Ext(base)
	if ext != "" {
		base = strings.TrimSuffix(base, ext)
	}
	var b strings.Builder
	count := 0
	for _, r := range base {
		if unicode.IsControl(r) || r == '[' || r == ']' || r == '(' || r == ')' || r == '\\' {
			continue
		}
		b.WriteRune(r)
		count++
		if count >= 60 {
			break
		}
	}
	alt := strings.TrimSpace(b.String())
	if alt == "" {
		return "图片"
	}
	return alt
}

func safeSiteSubdir(siteDir string, parts ...string) (string, error) {
	siteReal, err := filepath.EvalSymlinks(siteDir)
	if err != nil {
		return "", fmt.Errorf("读取站点目录失败")
	}
	siteReal = filepath.Clean(siteReal)
	cur := siteReal
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || strings.ContainsAny(part, `/\`) {
			return "", fmt.Errorf("无效的图片目录")
		}
		cur = filepath.Join(cur, part)
		if info, err := os.Lstat(cur); err == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				resolved, rerr := resolveSymlinkTarget(cur)
				if rerr != nil || !isSubpath(siteReal, resolved) {
					return "", fmt.Errorf("图片目录存在越界符号链接")
				}
				sinfo, serr := os.Stat(resolved)
				if serr != nil || !sinfo.IsDir() {
					return "", fmt.Errorf("图片目录无效")
				}
				cur = filepath.Clean(resolved)
				continue
			}
			if !info.IsDir() {
				return "", fmt.Errorf("图片目录被同名文件占用")
			}
		} else if os.IsNotExist(err) {
			if err := os.Mkdir(cur, 0755); err != nil {
				return "", fmt.Errorf("创建图片目录失败")
			}
		} else {
			return "", fmt.Errorf("检查图片目录失败")
		}
		if err := os.Chmod(cur, 0755); err != nil {
			return "", fmt.Errorf("设置图片目录权限失败")
		}
		resolved, err := filepath.EvalSymlinks(cur)
		if err != nil || !isSubpath(siteReal, resolved) {
			return "", fmt.Errorf("图片目录越界")
		}
		cur = filepath.Clean(resolved)
	}
	return cur, nil
}

func handleUpload(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	bad := func(status int, s string) { writeJSON(w, r, status, map[string]string{"error": s}) }
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		bad(http.StatusMethodNotAllowed, "不允许的请求方法")
		return
	}
	if err := verifyRequestWithContentType(r, cfg, "multipart/form-data"); err != nil {
		bad(http.StatusForbidden, err.Error())
		return
	}

	select {
	case uploadSem <- struct{}{}:
		defer func() { <-uploadSem }()
	default:
		bad(http.StatusTooManyRequests, "上传请求过多，请稍后重试")
		return
	}

	// 只读校验，不持有全局 mu：发布/构建期间上传也不会被长时间阻塞。
	var hash []byte
	dbErr := db.QueryRow("SELECT hash FROM admin WHERE id=1").Scan(&hash)
	setup := dbErr == sql.ErrNoRows
	if dbErr != nil && !setup {
		bad(http.StatusInternalServerError, "数据库错误")
		return
	}
	_, csrf, sessErr := sessionFor(r)
	if sessErr != nil {
		bad(http.StatusInternalServerError, "读取会话失败")
		return
	}
	if setup || csrf == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-CSRF")), []byte(csrf)) != 1 {
		bad(http.StatusUnauthorized, "请重新登录")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes+(64<<10))
	if err := r.ParseMultipartForm(maxUploadBytes); err != nil {
		if strings.Contains(err.Error(), "request body too large") {
			bad(http.StatusRequestEntityTooLarge, "图片大小不能超过 10 MiB")
			return
		}
		bad(http.StatusBadRequest, "无效的上传请求")
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		bad(http.StatusBadRequest, "请选择要上传的图片")
		return
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, maxUploadBytes+1))
	if err != nil {
		bad(http.StatusBadRequest, "读取图片失败")
		return
	}
	if len(data) == 0 {
		bad(http.StatusBadRequest, "图片内容为空")
		return
	}
	if len(data) > maxUploadBytes {
		bad(http.StatusRequestEntityTooLarge, "图片大小不能超过 10 MiB")
		return
	}

	ext, _, ok := detectSafeImageExt(data)
	if !ok {
		bad(http.StatusBadRequest, "仅支持 PNG、JPEG、GIF、WebP 图片")
		return
	}

	now := time.Now().UTC()
	year := now.Format("2006")
	month := now.Format("01")
	dir, err := safeSiteSubdir(cfg.SiteDir, "static", "images", year, month)
	if err != nil {
		bad(http.StatusInternalServerError, err.Error())
		return
	}
	fileName := "img-" + strings.ToLower(rand.Text())[:16] + ext
	dest := filepath.Join(dir, fileName)
	if err := atomicWriteFile(dest, data, 0644); err != nil {
		bad(http.StatusInternalServerError, "保存图片失败")
		return
	}
	origName := ""
	if header != nil {
		origName = header.Filename
	}
	urlPath := "/images/" + year + "/" + month + "/" + fileName
	writeJSON(w, r, http.StatusOK, map[string]string{
		"url": urlPath,
		"alt": sanitizeImageAlt(origName),
	})
}

func serveSiteImages(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	// 仅读取会话，不持有全局 mu：避免发布/构建期间图片预览被阻塞（SQLite WAL 支持并发读）。
	_, csrf, sessErr := sessionFor(r)
	if sessErr != nil || csrf == "" {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	rel := strings.TrimPrefix(r.URL.Path, "/images/")
	if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, "\\") || strings.Contains(rel, "\x00") {
		http.NotFound(w, r)
		return
	}
	cleaned := filepath.Clean(filepath.FromSlash(rel))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) || filepath.IsAbs(cleaned) {
		http.NotFound(w, r)
		return
	}
	mime, ok := safeImageMime(filepath.Ext(cleaned))
	if !ok {
		http.NotFound(w, r)
		return
	}

	siteReal, err := filepath.EvalSymlinks(cfg.SiteDir)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	siteReal = filepath.Clean(siteReal)
	imagesRoot, err := filepath.EvalSymlinks(filepath.Join(siteReal, "static", "images"))
	if err != nil || !isSubpath(siteReal, imagesRoot) {
		http.NotFound(w, r)
		return
	}
	imagesRoot = filepath.Clean(imagesRoot)
	candidate := filepath.Join(imagesRoot, cleaned)
	targetReal, err := filepath.EvalSymlinks(candidate)
	if err != nil || !isSubpath(imagesRoot, targetReal) || !isSubpath(siteReal, targetReal) {
		http.NotFound(w, r)
		return
	}
	info, err := os.Stat(targetReal)
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(targetReal)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	// ServeContent 流式输出并处理 HEAD、Range 与 If-Modified-Since，避免整图读入内存。
	http.ServeContent(w, r, "", info.ModTime(), f)
}
