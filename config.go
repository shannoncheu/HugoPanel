package main

import (
	"context"
	"fmt"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	BaseDir      string
	PublicURL    string
	PublicScheme string
	PublicHost   string
	CookieSecure bool
	TrustProxy   bool
	AllowedHosts map[string]bool
	SiteDir      string
	DataDir      string
	PublicDir    string
	ReleasesDir  string
	HugoBinary   string
	Bind         string
	Port         string
}

var cfg Config

func parseBoolEnv(key, val string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(val)) {
	case "true", "1":
		return true, nil
	case "false", "0":
		return false, nil
	default:
		return false, fmt.Errorf("无效的 %s 值: %q（仅支持 true/false/1/0）", key, val)
	}
}

func firstCSV(v string) string {
	first, _, _ := strings.Cut(v, ",")
	return strings.TrimSpace(first)
}

func normalizeHost(raw, scheme string) (string, error) {
	h := strings.TrimSpace(raw)
	if h == "" {
		return "", fmt.Errorf("空的主机名")
	}
	if strings.ContainsAny(h, " \t\r\n/\\@?#") {
		return "", fmt.Errorf("无效的主机名: %q", raw)
	}
	var host, port string
	if strings.HasPrefix(h, "[") {
		if strings.HasSuffix(h, "]") {
			host = strings.TrimSuffix(strings.TrimPrefix(h, "["), "]")
			if ip := net.ParseIP(host); ip == nil {
				return "", fmt.Errorf("无效的 IPv6 主机名: %q", raw)
			}
		} else {
			var err error
			host, port, err = net.SplitHostPort(h)
			if err != nil {
				return "", fmt.Errorf("无效的主机名: %q", raw)
			}
			if ip := net.ParseIP(host); ip == nil {
				return "", fmt.Errorf("无效的 IPv6 主机名: %q", raw)
			}
		}
	} else if strings.Contains(h, ":") {
		var err error
		host, port, err = net.SplitHostPort(h)
		if err != nil {
			return "", fmt.Errorf("无效的主机名: %q", raw)
		}
	} else {
		host = h
	}
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" {
		return "", fmt.Errorf("无效的主机名: %q", raw)
	}
	if port != "" {
		p, err := strconv.Atoi(port)
		if err != nil || p < 1 || p > 65535 {
			return "", fmt.Errorf("无效的端口: %q", port)
		}
		if (scheme == "http" && p == 80) || (scheme == "https" && p == 443) {
			port = ""
		}
	}
	if strings.Contains(host, ":") {
		if port != "" {
			return "[" + host + "]:" + port, nil
		}
		return "[" + host + "]", nil
	}
	if port != "" {
		return host + ":" + port, nil
	}
	return host, nil
}

func validatePublicURL(raw string) (normalized, scheme, host string, err error) {
	s := strings.TrimRight(strings.TrimSpace(raw), "/")
	u, err := url.Parse(s)
	if err != nil {
		return "", "", "", fmt.Errorf("无效的 PUBLIC_URL: %w", err)
	}
	scheme = strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", "", "", fmt.Errorf("PUBLIC_URL 必须使用 http 或 https 协议: %q", raw)
	}
	if u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", "", "", fmt.Errorf("PUBLIC_URL 不能包含用户信息、路径、查询参数或锚点: %q", raw)
	}
	host, err = normalizeHost(u.Host, scheme)
	if err != nil {
		return "", "", "", fmt.Errorf("PUBLIC_URL 主机无效: %w", err)
	}
	return scheme + "://" + host, scheme, host, nil
}

func hasDotDot(p string) bool {
	for _, part := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == ".." {
			return true
		}
	}
	return false
}

func isSubpath(base, target string) bool {
	baseClean := filepath.Clean(base)
	targetClean := filepath.Clean(target)
	rel, err := filepath.Rel(baseClean, targetClean)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func resolveSymlinkTarget(linkPath string) (string, error) {
	target, err := os.Readlink(linkPath)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(linkPath), target)
	}
	target = filepath.Clean(target)
	if resolved, err := filepath.EvalSymlinks(target); err == nil {
		return filepath.Clean(resolved), nil
	}
	return resolveNearestExisting(target)
}

func resolveNearestExisting(absPath string) (string, error) {
	cur := filepath.Clean(absPath)
	var suffix []string
	for {
		_, err := os.Lstat(cur)
		if err == nil {
			realCur, err := filepath.EvalSymlinks(cur)
			if err != nil {
				return "", err
			}
			for i := len(suffix) - 1; i >= 0; i-- {
				realCur = filepath.Join(realCur, suffix[i])
			}
			return filepath.Clean(realCur), nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return filepath.Clean(absPath), nil
		}
		suffix = append(suffix, filepath.Base(cur))
		cur = parent
	}
}

func validatePathWithinBase(baseReal, raw string, mustExist, mustBeDir bool) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", fmt.Errorf("路径配置不能为空")
	}
	if strings.ContainsRune(raw, 0) {
		return "", fmt.Errorf("路径包含非法空字符")
	}
	if hasDotDot(raw) {
		return "", fmt.Errorf("路径越界，禁止包含 '..': %q", raw)
	}
	absPath := raw
	if !filepath.IsAbs(absPath) {
		absPath = filepath.Join(baseReal, absPath)
	}
	absPath = filepath.Clean(absPath)
	if !isSubpath(baseReal, absPath) {
		return "", fmt.Errorf("路径超出允许目录 %s: %q", baseReal, raw)
	}
	if mustExist {
		info, err := os.Stat(absPath)
		if err != nil {
			return "", fmt.Errorf("路径不存在或不可访问 %q: %w", raw, err)
		}
		realPath, err := filepath.EvalSymlinks(absPath)
		if err != nil {
			return "", fmt.Errorf("解析路径失败 %q: %w", raw, err)
		}
		realPath = filepath.Clean(realPath)
		if !isSubpath(baseReal, realPath) {
			return "", fmt.Errorf("检测到符号链接逃逸: %q -> %q", raw, realPath)
		}
		if mustBeDir && !info.IsDir() {
			return "", fmt.Errorf("路径不是目录: %q", raw)
		}
		return realPath, nil
	}
	ancestorReal, err := resolveNearestExisting(filepath.Dir(absPath))
	if err != nil {
		return "", fmt.Errorf("检查父目录失败 %q: %w", raw, err)
	}
	if !isSubpath(baseReal, ancestorReal) {
		return "", fmt.Errorf("检测到父目录符号链接逃逸: %q -> %q", raw, ancestorReal)
	}
	if linfo, err := os.Lstat(absPath); err == nil {
		if linfo.Mode()&os.ModeSymlink != 0 {
			resolved, err := resolveSymlinkTarget(absPath)
			if err != nil {
				return "", fmt.Errorf("解析符号链接失败 %q: %w", raw, err)
			}
			if !isSubpath(baseReal, resolved) {
				return "", fmt.Errorf("检测到符号链接逃逸: %q -> %q", raw, resolved)
			}
		} else if mustBeDir && !linfo.IsDir() {
			return "", fmt.Errorf("路径不是目录: %q", raw)
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}
	return filepath.Join(ancestorReal, filepath.Base(absPath)), nil
}

func checkNoSymlinkEscape(rootReal string) error {
	return filepath.WalkDir(rootReal, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink == 0 {
			return nil
		}
		resolved, err := resolveSymlinkTarget(path)
		if err != nil {
			return fmt.Errorf("符号链接无效 %q: %w", path, err)
		}
		if !isSubpath(rootReal, resolved) {
			return fmt.Errorf("检测到符号链接逃逸: %q -> %q", path, resolved)
		}
		return nil
	})
}

func resolveDefaultHugo(baseDir string) string {
	candidates := []string{filepath.Join(baseDir, "tools", "hugo")}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "tools", "hugo"))
	}
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() && info.Mode()&0111 != 0 {
			return c
		}
	}
	if p, err := exec.LookPath("hugo"); err == nil {
		return p
	}
	return filepath.Join(baseDir, "tools", "hugo")
}

func validateHugoBinary(bin string) (string, error) {
	if strings.TrimSpace(bin) == "" {
		return "", fmt.Errorf("HUGO_BINARY 不能为空")
	}
	if strings.ContainsRune(bin, 0) {
		return "", fmt.Errorf("HUGO_BINARY 包含非法字符")
	}
	resolved := bin
	if !strings.ContainsRune(bin, filepath.Separator) {
		var err error
		resolved, err = exec.LookPath(bin)
		if err != nil {
			return "", fmt.Errorf("找不到 Hugo 可执行文件 %q: %w", bin, err)
		}
	} else {
		var err error
		resolved, err = filepath.Abs(bin)
		if err != nil {
			return "", err
		}
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", fmt.Errorf("Hugo 可执行文件不可访问 %q: %w", resolved, err)
	}
	if info.IsDir() || info.Mode()&0111 == 0 {
		return "", fmt.Errorf("Hugo 路径不可执行: %q", resolved)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, resolved, "version")
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("Hugo 可执行文件运行失败 %q: %w (%s)", resolved, err, strings.TrimSpace(string(out)))
	}
	return resolved, nil
}

func loadConfigFromEnv(baseDir string, getenv func(string) (string, bool)) (Config, error) {
	c := Config{
		BaseDir:      baseDir,
		AllowedHosts: map[string]bool{},
		Bind:         "127.0.0.1",
		Port:         "55530",
	}
	if v, ok := getenv("WISH_BIND"); ok && strings.TrimSpace(v) == "0.0.0.0" {
		c.Bind = "0.0.0.0"
	}
	if v, ok := getenv("WISH_SMOKE"); ok && strings.TrimSpace(v) == "1" {
		c.Port = "55532"
	}
	if v, ok := getenv("TRUST_PROXY"); ok && strings.TrimSpace(v) != "" {
		b, err := parseBoolEnv("TRUST_PROXY", v)
		if err != nil {
			return c, err
		}
		c.TrustProxy = b
	}
	if v, ok := getenv("PUBLIC_URL"); ok && strings.TrimSpace(v) != "" {
		norm, scheme, host, err := validatePublicURL(v)
		if err != nil {
			return c, err
		}
		c.PublicURL = norm
		c.PublicScheme = scheme
		c.PublicHost = host
		c.AllowedHosts[host] = true
	}
	if v, ok := getenv("COOKIE_SECURE"); ok && strings.TrimSpace(v) != "" {
		b, err := parseBoolEnv("COOKIE_SECURE", v)
		if err != nil {
			return c, err
		}
		c.CookieSecure = b
	} else {
		c.CookieSecure = c.PublicScheme == "https"
	}
	if v, ok := getenv("ALLOWED_HOSTS"); ok && strings.TrimSpace(v) != "" {
		for _, item := range strings.Split(v, ",") {
			item = strings.TrimSpace(item)
			if item == "" {
				return c, fmt.Errorf("ALLOWED_HOSTS 包含空项: %q", v)
			}
			host, err := normalizeHost(item, c.PublicScheme)
			if err != nil {
				return c, fmt.Errorf("ALLOWED_HOSTS 无效: %w", err)
			}
			c.AllowedHosts[host] = true
		}
	}
	if len(c.AllowedHosts) == 0 {
		for _, h := range []string{
			"127.0.0.1:" + c.Port,
			"localhost:" + c.Port,
			"127.0.0.1:55531",
			"localhost:55531",
		} {
			c.AllowedHosts[h] = true
		}
	}

	readPath := func(key, fallback string) (string, error) {
		v, ok := getenv(key)
		if ok {
			if strings.TrimSpace(v) == "" {
				return "", fmt.Errorf("%s 不能为空", key)
			}
			return strings.TrimSpace(v), nil
		}
		return fallback, nil
	}
	var err error
	if c.SiteDir, err = readPath("SITE_DIR", filepath.Join(baseDir, "site")); err != nil {
		return c, err
	}
	if c.DataDir, err = readPath("DATA_DIR", filepath.Join(baseDir, "data")); err != nil {
		return c, err
	}
	if c.PublicDir, err = readPath("PUBLIC_DIR", filepath.Join(baseDir, "public")); err != nil {
		return c, err
	}
	if c.ReleasesDir, err = readPath("RELEASES_DIR", filepath.Join(baseDir, "releases")); err != nil {
		return c, err
	}
	if c.HugoBinary, err = readPath("HUGO_BINARY", resolveDefaultHugo(baseDir)); err != nil {
		return c, err
	}
	return c, nil
}

func validateConfig(c *Config) error {
	if strings.TrimSpace(c.BaseDir) == "" {
		return fmt.Errorf("BASE_DIR 不能为空")
	}
	absBase, err := filepath.Abs(c.BaseDir)
	if err != nil {
		return err
	}
	baseReal, err := filepath.EvalSymlinks(absBase)
	if err != nil {
		return fmt.Errorf("BASE_DIR 不存在或不可访问 %q: %w", c.BaseDir, err)
	}
	c.BaseDir = filepath.Clean(baseReal)

	siteReal, err := validatePathWithinBase(c.BaseDir, c.SiteDir, true, true)
	if err != nil {
		return fmt.Errorf("SITE_DIR 校验失败: %w", err)
	}
	c.SiteDir = siteReal

	blogReal, err := validatePathWithinBase(c.SiteDir, filepath.Join(c.SiteDir, "content", "blog"), true, true)
	if err != nil {
		return fmt.Errorf("SITE_DIR/content/blog 校验失败: %w", err)
	}
	if !isSubpath(c.SiteDir, blogReal) {
		return fmt.Errorf("SITE_DIR/content/blog 越界")
	}
	if err := checkNoSymlinkEscape(c.SiteDir); err != nil {
		return fmt.Errorf("SITE_DIR 存在符号链接逃逸: %w", err)
	}

	dataPath, err := validatePathWithinBase(c.BaseDir, c.DataDir, false, true)
	if err != nil {
		return fmt.Errorf("DATA_DIR 校验失败: %w", err)
	}
	if err := os.MkdirAll(dataPath, 0700); err != nil {
		return fmt.Errorf("创建 DATA_DIR 失败: %w", err)
	}
	if err := os.Chmod(dataPath, 0700); err != nil {
		return fmt.Errorf("设置 DATA_DIR 权限失败: %w", err)
	}
	dataReal, err := filepath.EvalSymlinks(dataPath)
	if err != nil || !isSubpath(c.BaseDir, dataReal) {
		return fmt.Errorf("DATA_DIR 存在符号链接逃逸: %q", dataPath)
	}
	c.DataDir = filepath.Clean(dataReal)

	releasesPath, err := validatePathWithinBase(c.BaseDir, c.ReleasesDir, false, true)
	if err != nil {
		return fmt.Errorf("RELEASES_DIR 校验失败: %w", err)
	}
	if err := os.MkdirAll(releasesPath, 0755); err != nil {
		return fmt.Errorf("创建 RELEASES_DIR 失败: %w", err)
	}
	if err := os.Chmod(releasesPath, 0755); err != nil {
		return fmt.Errorf("设置 RELEASES_DIR 权限失败: %w", err)
	}
	releasesReal, err := filepath.EvalSymlinks(releasesPath)
	if err != nil || !isSubpath(c.BaseDir, releasesReal) {
		return fmt.Errorf("RELEASES_DIR 存在符号链接逃逸: %q", releasesPath)
	}
	c.ReleasesDir = filepath.Clean(releasesReal)

	publicPath, err := validatePathWithinBase(c.BaseDir, c.PublicDir, false, false)
	if err != nil {
		return fmt.Errorf("PUBLIC_DIR 校验失败: %w", err)
	}
	c.PublicDir = publicPath

	hugoBin, err := validateHugoBinary(c.HugoBinary)
	if err != nil {
		return err
	}
	c.HugoBinary = hugoBin
	return nil
}

func loadConfig() (Config, error) {
	baseDir, err := os.Getwd()
	if err != nil {
		return Config{}, err
	}
	if v, ok := os.LookupEnv("BASE_DIR"); ok {
		if strings.TrimSpace(v) == "" {
			return Config{}, fmt.Errorf("BASE_DIR 不能为空")
		}
		baseDir = strings.TrimSpace(v)
	}
	if abs, err := filepath.Abs(baseDir); err == nil {
		if realBase, err := filepath.EvalSymlinks(abs); err == nil {
			baseDir = filepath.Clean(realBase)
		}
	}
	c, err := loadConfigFromEnv(baseDir, os.LookupEnv)
	if err != nil {
		return Config{}, err
	}
	if err := validateConfig(&c); err != nil {
		return Config{}, err
	}
	return c, nil
}

func safeBlogPath(siteDir, file string) (string, error) {
	if !valid.MatchString(file) || file == "_index.md" {
		return "", fmt.Errorf("路径无效")
	}
	siteReal, err := filepath.EvalSymlinks(siteDir)
	if err != nil {
		return "", err
	}
	siteReal = filepath.Clean(siteReal)
	blogPath := filepath.Join(siteReal, "content", "blog")
	blogReal, err := validatePathWithinBase(siteReal, blogPath, true, true)
	if err != nil {
		return "", err
	}
	target := filepath.Join(blogReal, file)
	if linfo, err := os.Lstat(target); err == nil {
		if linfo.Mode()&os.ModeSymlink != 0 {
			resolved, err := resolveSymlinkTarget(target)
			if err != nil || !isSubpath(siteReal, resolved) {
				return "", fmt.Errorf("检测到符号链接逃逸")
			}
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}
	if !isSubpath(blogReal, target) {
		return "", fmt.Errorf("路径越界")
	}
	return target, nil
}

func hostAllowed(allowed map[string]bool, host, scheme string) bool {
	if allowed[host] {
		return true
	}
	if !strings.Contains(host, ":") {
		if scheme == "https" && allowed[host+":443"] {
			return true
		}
		if scheme == "http" && allowed[host+":80"] {
			return true
		}
	}
	return false
}

func verifyRequest(r *http.Request, c Config) error {
	return verifyRequestWithContentType(r, c, "application/json")
}

func verifyRequestWithContentType(r *http.Request, c Config, wantMediaType string) error {
	if r.Method != http.MethodPost {
		return fmt.Errorf("不允许的请求方法")
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != wantMediaType {
		return fmt.Errorf("需要 %s 请求", wantMediaType)
	}
	effScheme := "http"
	if r.TLS != nil {
		effScheme = "https"
	}
	effHost := strings.TrimSpace(r.Host)
	if c.TrustProxy {
		if xfh := firstCSV(r.Header.Get("X-Forwarded-Host")); xfh != "" {
			effHost = xfh
		}
		if xfp := strings.ToLower(firstCSV(r.Header.Get("X-Forwarded-Proto"))); xfp != "" {
			if xfp != "http" && xfp != "https" {
				return fmt.Errorf("无效的 X-Forwarded-Proto")
			}
			effScheme = xfp
		}
	}
	normHost, err := normalizeHost(effHost, effScheme)
	if err != nil {
		return fmt.Errorf("无效的 Host")
	}
	if !hostAllowed(c.AllowedHosts, normHost, effScheme) {
		return fmt.Errorf("不允许的 Host")
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return fmt.Errorf("缺少 Origin")
	}
	u, err := url.Parse(origin)
	if err != nil {
		return fmt.Errorf("无效的 Origin")
	}
	origScheme := strings.ToLower(u.Scheme)
	if (origScheme != "http" && origScheme != "https") || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("无效的 Origin")
	}
	origHost, err := normalizeHost(u.Host, origScheme)
	if err != nil {
		return fmt.Errorf("Origin 主机无效")
	}
	if origScheme != effScheme || origHost != normHost {
		return fmt.Errorf("Origin 与请求地址不匹配")
	}
	if c.PublicURL != "" && origHost == c.PublicHost && origScheme != c.PublicScheme {
		return fmt.Errorf("Origin 协议与 PUBLIC_URL 不匹配")
	}
	return nil
}
