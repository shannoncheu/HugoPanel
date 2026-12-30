package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func apiReq(t *testing.T, path string, body any, host, origin, xfh, xfp, csrf string, cookie *http.Cookie) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "http://"+host+"/api/"+path, bytes.NewReader(b))
	req.Host = host
	req.Header.Set("Content-Type", "application/json")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if xfh != "" {
		req.Header.Set("X-Forwarded-Host", xfh)
	}
	if xfp != "" {
		req.Header.Set("X-Forwarded-Proto", xfp)
	}
	if csrf != "" {
		req.Header.Set("X-CSRF", csrf)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	api(rec, req)
	var out map[string]any
	json.Unmarshal(rec.Body.Bytes(), &out)
	return rec, out
}

func makeStubHugo(t *testing.T, dir string) string {
	t.Helper()
	script := `#!/bin/sh
if [ "${1:-}" = "version" ]; then
  echo "hugo v0.169.0-stub"
  exit 0
fi
if [ -f fail.flag ]; then
  echo "simulated hugo failure" >&2
  exit 1
fi
dest="public"
prev=""
for arg in "$@"; do
  if [ "$prev" = "--destination" ]; then
    dest="$arg"
  fi
  prev="$arg"
done
mkdir -p "$dest"
echo "<!doctype html><html><body>home</body></html>" > "$dest/index.html"
for f in content/blog/*.md; do
  [ -f "$f" ] || continue
  url=$(grep -E '^url[[:space:]]*[:=]' "$f" | head -n1 | sed -E 's/^url[[:space:]]*[:=][[:space:]]*"?([^"]+)"?/\1/' | tr -d ' ')
  title=$(grep -E '^title[[:space:]]*[:=]' "$f" | head -n1 | sed -E 's/^title[[:space:]]*[:=][[:space:]]*"?([^"]+)"?/\1/')
  [ -n "$url" ] || continue
  out="$dest${url}"
  mkdir -p "$out"
  cat "$f" > "$out/index.html"
  echo "<!--TITLE:$title-->" >> "$out/index.html"
done
`
	bin := filepath.Join(dir, "hugo-stub")
	if err := os.WriteFile(bin, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	return bin
}

func TestProxyLocalDomainForwardedHostProtoCSRFAndErrors(t *testing.T) {
	_, cleanup := setupTestEnv(t)
	defer cleanup()

	// 1. 127.0.0.1 local access with default env config
	localCfg, err := loadConfigFromEnv(cfg.BaseDir, func(k string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	cfg.AllowedHosts = localCfg.AllowedHosts
	cfg.PublicURL = ""
	cfg.PublicScheme = ""
	cfg.PublicHost = ""
	cfg.TrustProxy = false
	cfg.CookieSecure = localCfg.CookieSecure

	rec, _ := apiReq(t, "status", map[string]any{}, "127.0.0.1:55530", "http://127.0.0.1:55530", "", "", "", nil)
	if rec.Code != 200 {
		t.Fatalf("expected 200 for 127.0.0.1 local access, got %d (%s)", rec.Code, rec.Body.String())
	}

	// Setup reverse proxy config via PUBLIC_URL + TRUST_PROXY=true
	env := map[string]string{
		"PUBLIC_URL":    "https://panel.example.com",
		"TRUST_PROXY":   "true",
		"ALLOWED_HOSTS": "panel.example.com,admin.example.com",
	}
	proxyCfg, err := loadConfigFromEnv(cfg.BaseDir, func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	if err != nil {
		t.Fatal(err)
	}
	cfg.PublicURL = proxyCfg.PublicURL
	cfg.PublicScheme = proxyCfg.PublicScheme
	cfg.PublicHost = proxyCfg.PublicHost
	cfg.TrustProxy = proxyCfg.TrustProxy
	cfg.AllowedHosts = proxyCfg.AllowedHosts
	cfg.CookieSecure = proxyCfg.CookieSecure

	if !cfg.CookieSecure {
		t.Fatal("expected COOKIE_SECURE to default to true when PUBLIC_URL is https")
	}

	// 2. Configured domain access (direct HTTPS Host header with forwarded proto)
	rec, _ = apiReq(t, "status", map[string]any{}, "panel.example.com", "https://panel.example.com", "", "https", "", nil)
	if rec.Code != 200 {
		t.Fatalf("expected 200 for configured domain, got %d (%s)", rec.Code, rec.Body.String())
	}

	// 3. Reverse proxy Host + 4. X-Forwarded-Host + 5. X-Forwarded-Proto=https
	rec, _ = apiReq(t, "status", map[string]any{}, "127.0.0.1:55530", "https://panel.example.com", "panel.example.com, edge.internal", "https, http", "", nil)
	if rec.Code != 200 {
		t.Fatalf("expected 200 for X-Forwarded-Host/Proto=https, got %d (%s)", rec.Code, rec.Body.String())
	}
	rec, _ = apiReq(t, "status", map[string]any{}, "127.0.0.1:55530", "https://admin.example.com", "admin.example.com", "https", "", nil)
	if rec.Code != 200 {
		t.Fatalf("expected 200 for secondary allowed host via X-Forwarded-Host, got %d (%s)", rec.Code, rec.Body.String())
	}

	// With TRUST_PROXY=false, X-Forwarded-Host must be ignored -> 403
	cfg.TrustProxy = false
	rec, _ = apiReq(t, "status", map[string]any{}, "127.0.0.1:55530", "https://panel.example.com", "panel.example.com", "https", "", nil)
	if rec.Code != 403 {
		t.Fatalf("expected 403 when TRUST_PROXY=false, got %d", rec.Code)
	}
	cfg.TrustProxy = true

	// 6. Unallowed Host -> 403
	rec, _ = apiReq(t, "status", map[string]any{}, "evil.example.com", "https://evil.example.com", "", "https", "", nil)
	if rec.Code != 403 {
		t.Fatalf("expected 403 for unallowed Host, got %d", rec.Code)
	}

	// 7. Origin mismatch (wrong host, wrong scheme, missing Origin) -> 403
	rec, _ = apiReq(t, "status", map[string]any{}, "panel.example.com", "https://other.example.com", "", "https", "", nil)
	if rec.Code != 403 {
		t.Fatalf("expected 403 for mismatched Origin host, got %d", rec.Code)
	}
	rec, _ = apiReq(t, "status", map[string]any{}, "panel.example.com", "http://panel.example.com", "", "https", "", nil)
	if rec.Code != 403 {
		t.Fatalf("expected 403 for mismatched Origin scheme, got %d", rec.Code)
	}
	rec, _ = apiReq(t, "status", map[string]any{}, "panel.example.com", "", "", "https", "", nil)
	if rec.Code != 403 {
		t.Fatalf("expected 403 for missing Origin, got %d", rec.Code)
	}

	// 9. COOKIE_SECURE=true on login + 8. CSRF mismatch -> 401
	rec, out := apiReq(t, "login", map[string]string{"Password": "valid-password-123"}, "127.0.0.1:55530", "https://panel.example.com", "panel.example.com", "https", "", nil)
	if rec.Code != 200 {
		t.Fatalf("expected 200 on login, got %d (%s)", rec.Code, rec.Body.String())
	}
	setCookie := rec.Header().Get("Set-Cookie")
	if !strings.Contains(setCookie, "Secure") || !strings.Contains(setCookie, "HttpOnly") || !strings.Contains(setCookie, "SameSite=Strict") || !strings.Contains(setCookie, "Max-Age=2592000") || !strings.Contains(setCookie, "Expires=") {
		t.Fatalf("missing expected secure cookie attributes: %q", setCookie)
	}
	cookie := rec.Result().Cookies()[0]
	csrf := out["token"].(string)

	rec, _ = apiReq(t, "list", map[string]any{}, "127.0.0.1:55530", "https://panel.example.com", "panel.example.com", "https", "wrong-csrf", cookie)
	if rec.Code != 401 {
		t.Fatalf("expected 401 for mismatched CSRF, got %d", rec.Code)
	}
	rec, _ = apiReq(t, "list", map[string]any{}, "127.0.0.1:55530", "https://panel.example.com", "panel.example.com", "https", csrf, cookie)
	if rec.Code != 200 {
		t.Fatalf("expected 200 with valid CSRF, got %d", rec.Code)
	}

	// 10. COOKIE_SECURE=false omits Secure attribute while keeping HttpOnly/SameSite/MaxAge/Expires
	cfg.CookieSecure = false
	rec, _ = apiReq(t, "login", map[string]string{"Password": "valid-password-123"}, "127.0.0.1:55530", "https://panel.example.com", "panel.example.com", "https", "", cookie)
	if rec.Code != 200 {
		t.Fatalf("expected 200 on second login, got %d", rec.Code)
	}
	setCookie = rec.Header().Get("Set-Cookie")
	if strings.Contains(setCookie, "Secure") {
		t.Fatalf("expected Secure attribute omitted when COOKIE_SECURE=false: %q", setCookie)
	}
	if !strings.Contains(setCookie, "HttpOnly") || !strings.Contains(setCookie, "SameSite=Strict") || !strings.Contains(setCookie, "Max-Age=2592000") || !strings.Contains(setCookie, "Expires=") {
		t.Fatalf("missing expected cookie attributes: %q", setCookie)
	}
}

func TestConfigPathValidationAndSymlinkEscape(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	hugoStub := makeStubHugo(t, base)

	makeValid := func(root string) {
		if err := os.MkdirAll(filepath.Join(root, "site/content/blog"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	makeValid(base)

	baseEnv := func(overrides map[string]string) func(string) (string, bool) {
		m := map[string]string{
			"SITE_DIR":     filepath.Join(base, "site"),
			"DATA_DIR":     filepath.Join(base, "data"),
			"PUBLIC_DIR":   filepath.Join(base, "public"),
			"RELEASES_DIR": filepath.Join(base, "releases"),
			"HUGO_BINARY":  hugoStub,
		}
		for k, v := range overrides {
			m[k] = v
		}
		return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
	}

	// Valid config passes
	c, err := loadConfigFromEnv(base, baseEnv(nil))
	if err != nil {
		t.Fatal(err)
	}
	if err := validateConfig(&c); err != nil {
		t.Fatalf("expected valid config, got: %v", err)
	}

	// Empty path env var rejected
	for _, key := range []string{"SITE_DIR", "DATA_DIR", "PUBLIC_DIR", "RELEASES_DIR", "HUGO_BINARY"} {
		if _, err := loadConfigFromEnv(base, baseEnv(map[string]string{key: "   "})); err == nil {
			t.Fatalf("expected empty %s to be rejected", key)
		}
	}

	// Missing SITE_DIR rejected
	c, err = loadConfigFromEnv(base, baseEnv(map[string]string{"SITE_DIR": filepath.Join(base, "missing")}))
	if err != nil {
		t.Fatal(err)
	}
	if err := validateConfig(&c); err == nil {
		t.Fatal("expected missing SITE_DIR to be rejected")
	}

	// Path traversal (..) and outside base rejected
	for _, bad := range []string{"../escape", outside, filepath.Join(base, "site/../outside")} {
		c, err = loadConfigFromEnv(base, baseEnv(map[string]string{"SITE_DIR": bad}))
		if err != nil {
			t.Fatal(err)
		}
		if err := validateConfig(&c); err == nil {
			t.Fatalf("expected out-of-bounds SITE_DIR %q to be rejected", bad)
		}
	}

	// Missing/non-executable HUGO_BINARY rejected
	nonExec := filepath.Join(base, "not-exec")
	os.WriteFile(nonExec, []byte("#!/bin/sh\n"), 0644)
	for _, badBin := range []string{filepath.Join(base, "no-hugo"), nonExec} {
		c, err = loadConfigFromEnv(base, baseEnv(map[string]string{"HUGO_BINARY": badBin}))
		if err != nil {
			t.Fatal(err)
		}
		if err := validateConfig(&c); err == nil {
			t.Fatalf("expected invalid HUGO_BINARY %q to be rejected", badBin)
		}
	}

	// Symlink escape inside site/content/blog/escape.md -> outside
	extFile := filepath.Join(outside, "secret.md")
	os.WriteFile(extFile, []byte("secret"), 0644)
	escLink := filepath.Join(base, "site/content/blog/escape.md")
	if err := os.Symlink(extFile, escLink); err != nil {
		t.Fatal(err)
	}
	c, err = loadConfigFromEnv(base, baseEnv(nil))
	if err != nil {
		t.Fatal(err)
	}
	if err := validateConfig(&c); err == nil {
		t.Fatal("expected symlink file escape inside SITE_DIR to be rejected")
	}
	os.Remove(escLink)

	// Symlink escape for SITE_DIR itself -> outside
	os.MkdirAll(filepath.Join(outside, "extsite/content/blog"), 0755)
	siteLink := filepath.Join(base, "site-link")
	if err := os.Symlink(filepath.Join(outside, "extsite"), siteLink); err != nil {
		t.Fatal(err)
	}
	c, err = loadConfigFromEnv(base, baseEnv(map[string]string{"SITE_DIR": siteLink}))
	if err != nil {
		t.Fatal(err)
	}
	if err := validateConfig(&c); err == nil {
		t.Fatal("expected symlink SITE_DIR escape to be rejected")
	}
	os.Remove(siteLink)

	// Symlink escape for PUBLIC_DIR -> outside
	pubLink := filepath.Join(base, "pub-link")
	if err := os.Symlink(outside, pubLink); err != nil {
		t.Fatal(err)
	}
	c, err = loadConfigFromEnv(base, baseEnv(map[string]string{"PUBLIC_DIR": pubLink}))
	if err != nil {
		t.Fatal(err)
	}
	if err := validateConfig(&c); err == nil {
		t.Fatal("expected symlink PUBLIC_DIR escape to be rejected")
	}
}
