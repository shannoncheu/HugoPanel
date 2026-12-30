package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVersionedReleasesPermissionsRollbackAndRetention(t *testing.T) {
	tmp, cleanup := setupTestEnv(t)
	defer cleanup()

	cfg.HugoBinary = makeStubHugo(t, tmp)

	// Write initial article v1
	v1 := "+++\ntitle = \"Release V1\"\nurl = \"/p/1/\"\ndate = \"2025-12-01T10:00:00Z\"\ndraft = false\n+++\nV1 body\n"
	p := Post{File: "a.md", Text: v1, Base: digest(nil), Title: "Release V1", URL: "/p/1/"}
	if _, err := db.Exec("INSERT INTO drafts VALUES(?,?,?)", p.File, p.Text, p.Base); err != nil {
		t.Fatal(err)
	}

	// 11. Successful Hugo build switches current & sets permissions
	if _, err := build(context.Background(), p, false); err != nil {
		t.Fatalf("first publish failed: %v", err)
	}
	currentLink := filepath.Join(cfg.ReleasesDir, "current")
	rel1, err := os.Readlink(currentLink)
	if err != nil || !strings.HasPrefix(rel1, "release-") {
		t.Fatalf("expected current symlink to release-*, got %q err=%v", rel1, err)
	}
	pubTarget, err := os.Readlink(cfg.PublicDir)
	if err != nil {
		t.Fatalf("expected PUBLIC_DIR symlink, got err=%v", err)
	}
	if !strings.Contains(pubTarget, "current") {
		t.Fatalf("expected PUBLIC_DIR to point to current, got %q", pubTarget)
	}
	page1, err := os.ReadFile(filepath.Join(currentLink, "p/1/index.html"))
	if err != nil || !strings.Contains(string(page1), "V1 body") {
		t.Fatalf("unexpected v1 page: %q err=%v", string(page1), err)
	}

	// Verify permissions: release dirs 0755, files 0644, DATA_DIR 0700, wish.db 0600
	relInfo, err := os.Stat(filepath.Join(cfg.ReleasesDir, rel1))
	if err != nil || relInfo.Mode().Perm() != 0755 {
		t.Fatalf("expected release dir perm 0755, got %v err=%v", relInfo.Mode().Perm(), err)
	}
	pageInfo, err := os.Stat(filepath.Join(currentLink, "p/1/index.html"))
	if err != nil || pageInfo.Mode().Perm() != 0644 {
		t.Fatalf("expected release file perm 0644, got %v err=%v", pageInfo.Mode().Perm(), err)
	}
	dataInfo, err := os.Stat(cfg.DataDir)
	if err != nil || dataInfo.Mode().Perm() != 0700 {
		t.Fatalf("expected DATA_DIR perm 0700, got %v err=%v", dataInfo.Mode().Perm(), err)
	}
	dbInfo, err := os.Stat(filepath.Join(cfg.DataDir, "wish.db"))
	if err != nil || dbInfo.Mode().Perm() != 0600 {
		t.Fatalf("expected wish.db perm 0600, got %v err=%v", dbInfo.Mode().Perm(), err)
	}

	// 12. Hugo build failure leaves current unchanged
	failFlag := filepath.Join(cfg.SiteDir, "fail.flag")
	os.WriteFile(failFlag, []byte("fail"), 0644)
	pFail := Post{File: "a.md", Text: strings.ReplaceAll(v1, "V1 body", "VFAIL"), Base: digest([]byte(v1)), Title: "Fail", URL: "/p/1/"}
	if _, err := build(context.Background(), pFail, false); err == nil {
		t.Fatal("expected build failure when fail.flag exists")
	}
	afterFailRel, _ := os.Readlink(currentLink)
	if afterFailRel != rel1 {
		t.Fatalf("expected current unchanged (%q), got %q", rel1, afterFailRel)
	}
	os.Remove(failFlag)

	// 13. Publish failure after current switch rolls back current and source file
	afterReleaseSwitchHook = func(releasePath string) error {
		return errors.New("simulated post-switch failure")
	}
	vBad := strings.ReplaceAll(v1, "V1 body", "VROLLBACK")
	pRollback := Post{File: "a.md", Text: vBad, Base: digest([]byte(v1)), Title: "Rollback", URL: "/p/1/"}
	if _, err := build(context.Background(), pRollback, false); err == nil {
		t.Fatal("expected publish error from hook")
	}
	afterReleaseSwitchHook = nil
	afterRollbackRel, _ := os.Readlink(currentLink)
	if afterRollbackRel != rel1 {
		t.Fatalf("expected current rolled back to %q, got %q", rel1, afterRollbackRel)
	}
	pageAfterRollback, err := os.ReadFile(filepath.Join(currentLink, "p/1/index.html"))
	if err != nil || !strings.Contains(string(pageAfterRollback), "V1 body") {
		t.Fatalf("expected old version still readable after rollback, got %q err=%v", string(pageAfterRollback), err)
	}
	diskSrc, _ := os.ReadFile(filepath.Join(cfg.SiteDir, "content/blog/a.md"))
	if string(diskSrc) != v1 {
		t.Fatalf("expected source rolled back to v1, got %q", string(diskSrc))
	}
	rels, _ := listReleases(cfg.ReleasesDir)
	if len(rels) != 1 {
		t.Fatalf("expected failed release dir removed, got %v", rels)
	}

	// 14. 5 total consecutive publishes keep the latest 3 versions
	curText := v1
	for _, label := range []string{"V2", "V3", "V4", "V5"} {
		nextText := strings.ReplaceAll(v1, "V1 body", label+" body")
		pn := Post{File: "a.md", Text: nextText, Base: digest([]byte(curText)), Title: label, URL: "/p/1/"}
		if _, err := build(context.Background(), pn, false); err != nil {
			t.Fatalf("publish %s failed: %v", label, err)
		}
		curText = nextText
	}
	rels, err = listReleases(cfg.ReleasesDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(rels) != 3 {
		t.Fatalf("expected exactly 3 releases retained, got %d: %v", len(rels), rels)
	}
	finalRel, _ := os.Readlink(currentLink)
	if finalRel != rels[len(rels)-1] {
		t.Fatalf("expected current=%q to match newest release %q", finalRel, rels[len(rels)-1])
	}
	finalPage, err := os.ReadFile(filepath.Join(cfg.PublicDir, "p/1/index.html"))
	if err != nil || !strings.Contains(string(finalPage), "V5 body") {
		t.Fatalf("expected V5 body via PUBLIC_DIR, got %q err=%v", string(finalPage), err)
	}
}

func TestHandleTagsDeleteAtomicRollback(t *testing.T) {
	tmp, cleanup := setupTestEnv(t)
	defer cleanup()

	cfg.HugoBinary = makeStubHugo(t, tmp)
	postV1 := "+++\ntitle = \"Tag Rollback\"\nurl = \"/p/1/\"\ndate = \"2025-12-01T10:00:00Z\"\ntags = [\"DropMe\", \"KeepMe\"]\ndraft = false\n+++\nTag rollback body\n"
	p := Post{File: "tag.md", Text: postV1, Base: digest(nil), Title: "Tag Rollback", URL: "/p/1/"}
	if _, err := build(context.Background(), p, false); err != nil {
		t.Fatalf("initial publish failed: %v", err)
	}
	currentLink := filepath.Join(cfg.ReleasesDir, "current")
	rel1, err := os.Readlink(currentLink)
	if err != nil {
		t.Fatalf("readlink current failed: %v", err)
	}

	// 1. Hugo build failure leaves SITE_DIR markdown untouched and current unchanged
	failFlag := filepath.Join(cfg.SiteDir, "fail.flag")
	if err := os.WriteFile(failFlag, []byte("fail"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, code, err := handleTagsDelete(context.Background(), "DropMe"); err == nil || code != 422 {
		t.Fatalf("expected 422 on hugo build failure, got code=%d err=%v", code, err)
	}
	diskAfterFail, _ := os.ReadFile(filepath.Join(cfg.SiteDir, "content/blog/tag.md"))
	if string(diskAfterFail) != postV1 {
		t.Fatalf("expected tag.md untouched on build failure, got %q", string(diskAfterFail))
	}
	relAfterFail, _ := os.Readlink(currentLink)
	if relAfterFail != rel1 {
		t.Fatalf("expected current unchanged (%q), got %q", rel1, relAfterFail)
	}
	os.Remove(failFlag)

	// 2. Post-switch hook failure rolls back BOTH markdown files and current symlink
	afterReleaseSwitchHook = func(releasePath string) error {
		return errors.New("simulated hook failure")
	}
	if _, code, err := handleTagsDelete(context.Background(), "DropMe"); err == nil || code != 422 {
		t.Fatalf("expected error on hook failure, got code=%d err=%v", code, err)
	}
	afterReleaseSwitchHook = nil

	diskAfterHook, _ := os.ReadFile(filepath.Join(cfg.SiteDir, "content/blog/tag.md"))
	if string(diskAfterHook) != postV1 {
		t.Fatalf("expected tag.md rolled back to original, got %q", string(diskAfterHook))
	}
	relAfterHook, _ := os.Readlink(currentLink)
	if relAfterHook != rel1 {
		t.Fatalf("expected current rolled back to %q, got %q", rel1, relAfterHook)
	}
	rels, _ := listReleases(cfg.ReleasesDir)
	if len(rels) != 1 {
		t.Fatalf("expected failed release removed, got %v", rels)
	}
}

func TestStageSiteDirSymlinksAndOverlays(t *testing.T) {
	tmp, cleanup := setupTestEnv(t)
	defer cleanup()

	themeDir := filepath.Join(cfg.SiteDir, "themes", "demo")
	if err := os.MkdirAll(themeDir, 0755); err != nil {
		t.Fatal(err)
	}
	targetFile := filepath.Join(themeDir, "base.html")
	if err := os.WriteFile(targetFile, []byte("<html>theme</html>"), 0644); err != nil {
		t.Fatal(err)
	}
	internalLink := filepath.Join(themeDir, "alias.html")
	if err := os.Symlink("base.html", internalLink); err != nil {
		t.Fatal(err)
	}
	origPost := "+++\ntitle = \"Orig\"\nurl = \"/p/1/\"\n+++\nOriginal body"
	origPath := filepath.Join(cfg.SiteDir, "content/blog/orig.md")
	if err := os.WriteFile(origPath, []byte(origPost), 0644); err != nil {
		t.Fatal(err)
	}
	pubDir := filepath.Join(cfg.SiteDir, "public")
	if err := os.MkdirAll(pubDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pubDir, "stale.html"), []byte("stale"), 0644); err != nil {
		t.Fatal(err)
	}
	resDir := filepath.Join(cfg.SiteDir, "resources")
	if err := os.MkdirAll(resDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(resDir, "asset.txt"), []byte("res"), 0644); err != nil {
		t.Fatal(err)
	}

	imgDir := filepath.Join(cfg.SiteDir, "static", "images")
	if err := os.MkdirAll(imgDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(imgDir, atomicTmpPrefix+"123"), []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}

	overlay := "+++\ntitle = \"Overlay\"\nurl = \"/p/1/\"\n+++\nOverlay body"
	stageDir := filepath.Join(tmp, "stage-ok")
	if err := os.MkdirAll(stageDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := stageSiteDir(cfg.SiteDir, stageDir, map[string][]byte{"content/blog/orig.md": []byte(overlay)}); err != nil {
		t.Fatalf("stageSiteDir failed on valid internal symlink: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(stageDir, "static", "images", atomicTmpPrefix+"123")); !os.IsNotExist(err) {
		t.Fatalf("expected atomic temp file to be skipped in stage, err=%v", err)
	}

	// Internal symlink preserved
	linkDst, err := os.Readlink(filepath.Join(stageDir, "themes/demo/alias.html"))
	if err != nil || linkDst != "base.html" {
		t.Fatalf("expected internal symlink preserved, got %q err=%v", linkDst, err)
	}
	// Overlay written as independent file; original SITE_DIR file untouched
	stagedPost, _ := os.ReadFile(filepath.Join(stageDir, "content/blog/orig.md"))
	if string(stagedPost) != overlay {
		t.Fatalf("unexpected staged overlay: %q", string(stagedPost))
	}
	diskPost, _ := os.ReadFile(origPath)
	if string(diskPost) != origPost {
		t.Fatalf("original SITE_DIR file was mutated: %q", string(diskPost))
	}
	// Top-level public/ skipped
	if _, err := os.Stat(filepath.Join(stageDir, "public")); !os.IsNotExist(err) {
		t.Fatalf("expected top-level public/ skipped in stage, err=%v", err)
	}
	// resources/ copied (different inode)
	origResInfo, _ := os.Stat(filepath.Join(resDir, "asset.txt"))
	stagedResInfo, err := os.Stat(filepath.Join(stageDir, "resources/asset.txt"))
	if err != nil || os.SameFile(origResInfo, stagedResInfo) {
		t.Fatalf("expected resources/ copied rather than hard-linked, err=%v", err)
	}

	// Escaping symlink must be rejected
	outside := filepath.Join(tmp, "secret.txt")
	os.WriteFile(outside, []byte("secret"), 0600)
	if err := os.Symlink(outside, filepath.Join(cfg.SiteDir, "evil-link")); err != nil {
		t.Fatal(err)
	}
	stageBad := filepath.Join(tmp, "stage-bad")
	os.MkdirAll(stageBad, 0755)
	if err := stageSiteDir(cfg.SiteDir, stageBad, nil); err == nil {
		t.Fatal("expected stageSiteDir to reject escaping symlink")
	}
}
