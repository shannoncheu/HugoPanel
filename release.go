package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const keepReleases = 3

var afterReleaseSwitchHook func(releasePath string) error
var validReleaseName = regexp.MustCompile("^release-[0-9]{8}-[0-9]{6}(?:-[0-9]+)*$")

type ReleaseInfo struct {
	Name    string `json:"name"`
	Time    string `json:"time"`
	Current bool   `json:"current"`
}

type diskFileChange struct {
	file     string
	dest     string
	oldBytes []byte
	newBytes []byte
	remove   bool
}

func copyDirReadable(src, dst string) error {
	srcReal, err := filepath.EvalSymlinks(src)
	if err != nil {
		return err
	}
	srcReal = filepath.Clean(srcReal)
	if err := os.MkdirAll(dst, 0755); err != nil {
		return err
	}
	if err := os.Chmod(dst, 0755); err != nil {
		return err
	}
	return filepath.WalkDir(srcReal, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcReal, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		target := filepath.Join(dst, rel)
		switch {
		case d.Type().IsDir():
			if err := os.MkdirAll(target, 0755); err != nil {
				return err
			}
			return os.Chmod(target, 0755)
		case d.Type()&os.ModeSymlink != 0:
			resolved, err := resolveSymlinkTarget(path)
			if err != nil || !isSubpath(srcReal, resolved) {
				return fmt.Errorf("构建产物包含越界符号链接: %s", rel)
			}
			linkTarget, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(linkTarget, target)
		case d.Type().IsRegular():
			in, err := os.Open(path)
			if err != nil {
				return err
			}
			defer in.Close()
			out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, in); err != nil {
				out.Close()
				return err
			}
			if err := out.Close(); err != nil {
				return err
			}
			return os.Chmod(target, 0644)
		default:
			return fmt.Errorf("构建产物包含不支持的文件类型: %s", rel)
		}
	})
}

func normalizeReleaseDir(dir string) error {
	dirReal, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	dirReal = filepath.Clean(dirReal)
	if err := os.Chmod(dirReal, 0755); err != nil {
		return err
	}
	return filepath.WalkDir(dirReal, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == dirReal {
			return nil
		}
		rel, err := filepath.Rel(dirReal, path)
		if err != nil {
			return err
		}
		switch {
		case d.Type().IsDir():
			return os.Chmod(path, 0755)
		case d.Type()&os.ModeSymlink != 0:
			resolved, err := resolveSymlinkTarget(path)
			if err != nil || !isSubpath(dirReal, resolved) {
				return fmt.Errorf("构建产物包含越界符号链接: %s", rel)
			}
			return nil
		case d.Type().IsRegular():
			return os.Chmod(path, 0644)
		default:
			return fmt.Errorf("构建产物包含不支持的文件类型: %s", rel)
		}
	})
}

// atomicTmpPrefix 是 atomicWriteFile 临时文件名前缀；stageSiteDir 会跳过此类文件。
const atomicTmpPrefix = ".write-tmp-"

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, atomicTmpPrefix+"*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	if err := os.Chmod(path, perm); err != nil {
		return err
	}
	invalidateMDCache(path)
	return nil
}

func atomicSwitchSymlink(linkPath, target string) error {
	dir := filepath.Dir(linkPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	tmpLink := filepath.Join(dir, ".link-tmp-"+rand.Text())
	if err := os.Symlink(target, tmpLink); err != nil {
		return err
	}
	if err := os.Rename(tmpLink, linkPath); err != nil {
		os.Remove(tmpLink)
		return err
	}
	return nil
}

func listReleases(releasesDir string) ([]string, error) {
	entries, err := os.ReadDir(releasesDir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if entry.Type().IsDir() && strings.HasPrefix(entry.Name(), "release-") {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}

func pruneOldReleases(releasesDir string, keep int) {
	if keep < 1 {
		keep = keepReleases
	}
	releases, err := listReleases(releasesDir)
	if err != nil {
		log.Printf("list releases failed: %v", err)
		return
	}
	if len(releases) <= keep {
		return
	}
	currentTarget := ""
	if target, err := os.Readlink(filepath.Join(releasesDir, "current")); err == nil {
		currentTarget = filepath.Base(filepath.Clean(target))
	}
	cutoff := len(releases) - keep
	for _, name := range releases[:cutoff] {
		if name == currentTarget {
			continue
		}
		if err := os.RemoveAll(filepath.Join(releasesDir, name)); err != nil {
			log.Printf("prune release %s failed: %v", name, err)
		}
	}
}

func cleanupStages(releasesDir string) {
	entries, err := os.ReadDir(releasesDir)
	if err != nil {
		log.Printf("stage cleanup read failed: %v", err)
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".stage-") || strings.HasPrefix(name, ".link-tmp-") {
			if err := os.RemoveAll(filepath.Join(releasesDir, name)); err != nil {
				log.Printf("failed to remove leftover %s: %v", name, err)
			}
		}
	}
}

func allocateReleaseDir(releasesDir string) (name, fullPath string, err error) {
	stamp := time.Now().UTC().Format("20060102-150405.000000000")
	stamp = strings.ReplaceAll(stamp, ".", "-")
	for i := 0; i < 1000; i++ {
		candidate := "release-" + stamp
		if i > 0 {
			candidate = fmt.Sprintf("%s-%d", candidate, i)
		}
		full := filepath.Join(releasesDir, candidate)
		if err := os.Mkdir(full, 0755); err == nil {
			if err := os.Chmod(full, 0755); err != nil {
				os.RemoveAll(full)
				return "", "", err
			}
			return candidate, full, nil
		} else if !os.IsExist(err) {
			return "", "", err
		}
	}
	return "", "", fmt.Errorf("无法分配唯一发布目录")
}

func copyFileWithPerm(src, dst string, perm os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func stageSiteDir(srcDir, dstDir string, overlays map[string][]byte) error {
	srcReal, err := filepath.EvalSymlinks(srcDir)
	if err != nil {
		return err
	}
	srcReal = filepath.Clean(srcReal)
	overlaySet := make(map[string]bool, len(overlays))
	for rel := range overlays {
		overlaySet[filepath.Clean(rel)] = true
	}
	resourcesPrefix := "resources" + string(filepath.Separator)
	err = filepath.WalkDir(srcReal, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(srcReal, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		relClean := filepath.Clean(rel)
		if relClean == "public" && d.IsDir() {
			return filepath.SkipDir
		}
		target := filepath.Join(dstDir, relClean)
		switch {
		case d.Type().IsDir():
			return os.MkdirAll(target, 0755)
		case d.Type()&os.ModeSymlink != 0:
			resolved, err := resolveSymlinkTarget(path)
			if err != nil || !isSubpath(srcReal, resolved) {
				return fmt.Errorf("站点目录存在不安全的符号链接: %s", relClean)
			}
			linkTarget, err := os.Readlink(path)
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				return err
			}
			return os.Symlink(linkTarget, target)
		case d.Type().IsRegular():
			if overlaySet[relClean] {
				return nil
			}
			// 跳过 atomicWriteFile 的临时文件（例如并发上传图片时的半成品），避免其进入发布产物。
			if strings.HasPrefix(d.Name(), atomicTmpPrefix) {
				return nil
			}
			if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				return err
			}
			var cpErr error
			if relClean == "resources" || strings.HasPrefix(relClean, resourcesPrefix) {
				cpErr = copyFileWithPerm(path, target, 0644)
			} else if err := os.Link(path, target); err != nil {
				cpErr = copyFileWithPerm(path, target, 0644)
			}
			// 遍历期间文件被并发移除或重命名时直接跳过，而不是让整次发布失败。
			if cpErr != nil && os.IsNotExist(cpErr) {
				if _, statErr := os.Lstat(path); os.IsNotExist(statErr) {
					return nil
				}
			}
			return cpErr
		default:
			return fmt.Errorf("站点目录包含不支持的文件类型: %s", relClean)
		}
	})
	if err != nil {
		return err
	}
	for rel, data := range overlays {
		if data == nil {
			continue
		}
		target := filepath.Join(dstDir, filepath.Clean(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(target, data, 0644); err != nil {
			return err
		}
	}
	return nil
}

func prepareStage(ctx context.Context, overlays map[string][]byte) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", fmt.Errorf("构建已取消或超时")
	}
	stageDir, err := os.MkdirTemp(cfg.ReleasesDir, ".stage-")
	if err != nil {
		return "", err
	}
	if err := stageSiteDir(cfg.SiteDir, stageDir, overlays); err != nil {
		os.RemoveAll(stageDir)
		return "", err
	}
	if err := ctx.Err(); err != nil {
		os.RemoveAll(stageDir)
		return "", fmt.Errorf("构建已取消或超时")
	}
	return stageDir, nil
}

func runHugo(ctx context.Context, stageDir string, preview bool) error {
	args := []string{"--destination", "public"}
	if preview {
		args = append(args, "-D", "-F")
	} else {
		args = append([]string{"--gc", "--minify", "--cleanDestinationDir"}, args...)
	}
	cmd := exec.CommandContext(ctx, cfg.HugoBinary, args...)
	cmd.Dir = stageDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		log.Print(string(out))
		return fmt.Errorf("Hugo 构建失败，请检查文章或构建日志")
	}
	return nil
}

func runHugoPreview(reqCtx context.Context, stageDir, targetURL string) (string, error) {
	ctx, cancel := context.WithTimeout(reqCtx, 30*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return "", fmt.Errorf("构建已取消或超时")
	}
	if err := runHugo(ctx, stageDir, true); err != nil {
		return "", err
	}
	targetRel := filepath.Join(filepath.FromSlash(strings.TrimPrefix(targetURL, "/")), "index.html")
	page, err := os.ReadFile(filepath.Join(stageDir, "public", targetRel))
	if err != nil {
		return "", fmt.Errorf("未生成目标页面，请检查日期、短链和 draft 字段")
	}
	return string(page), nil
}

func moveBuiltToRelease(builtPublic, releasesDir string) (releaseName, releasePath string, err error) {
	if err := normalizeReleaseDir(builtPublic); err != nil {
		return "", "", err
	}
	releaseName, releasePath, err = allocateReleaseDir(releasesDir)
	if err != nil {
		return "", "", err
	}
	if err := os.Rename(builtPublic, releasePath); err != nil {
		if copyErr := copyDirReadable(builtPublic, releasePath); copyErr != nil {
			os.RemoveAll(releasePath)
			return "", "", copyErr
		}
	}
	if err := os.Chmod(releasePath, 0755); err != nil {
		os.RemoveAll(releasePath)
		return "", "", err
	}
	return releaseName, releasePath, nil
}

func switchReleaseLinks(releasesDir, releaseName, publicDir string) (func(), error) {
	releasePath := filepath.Join(releasesDir, releaseName)
	currentPath := filepath.Join(releasesDir, "current")
	prevTarget, prevErr := os.Readlink(currentPath)
	hadPrevCurrent := prevErr == nil
	if prevErr != nil && !os.IsNotExist(prevErr) {
		os.RemoveAll(releasePath)
		return nil, prevErr
	}

	var (
		changedPublic    bool
		hadPrevPublic    bool
		prevPublicTarget string
	)
	rollback := func() {
		if changedPublic {
			if hadPrevPublic {
				if err := atomicSwitchSymlink(publicDir, prevPublicTarget); err != nil {
					log.Printf("rollback public link failed: %v", err)
				}
			} else {
				os.Remove(publicDir)
			}
		}
		if hadPrevCurrent {
			if err := atomicSwitchSymlink(currentPath, prevTarget); err != nil {
				log.Printf("rollback current link failed: %v", err)
			}
		} else {
			os.Remove(currentPath)
		}
		os.RemoveAll(releasePath)
	}

	if err := atomicSwitchSymlink(currentPath, releaseName); err != nil {
		rollback()
		return nil, err
	}

	if filepath.Clean(publicDir) != filepath.Clean(currentPath) {
		linfo, lerr := os.Lstat(publicDir)
		switch {
		case os.IsNotExist(lerr):
			linkTarget := currentPath
			if relTarget, err := filepath.Rel(filepath.Dir(publicDir), currentPath); err == nil {
				linkTarget = relTarget
			}
			if err := atomicSwitchSymlink(publicDir, linkTarget); err != nil {
				rollback()
				return nil, err
			}
			changedPublic = true
		case lerr == nil && linfo.Mode()&os.ModeSymlink != 0:
			prevPublicTarget, _ = os.Readlink(publicDir)
			hadPrevPublic = true
			linkTarget := currentPath
			if relTarget, err := filepath.Rel(filepath.Dir(publicDir), currentPath); err == nil {
				linkTarget = relTarget
			}
			if prevPublicTarget != linkTarget {
				if err := atomicSwitchSymlink(publicDir, linkTarget); err != nil {
					rollback()
					return nil, err
				}
				changedPublic = true
			}
		case lerr == nil:
			log.Printf("PUBLIC_DIR %s is a non-symlink directory; leaving it untouched while RELEASES_DIR/current points to %s", publicDir, releaseName)
		default:
			rollback()
			return nil, lerr
		}
	}

	if afterReleaseSwitchHook != nil {
		if err := afterReleaseSwitchHook(releasePath); err != nil {
			rollback()
			return nil, err
		}
	}
	return rollback, nil
}

func build(reqCtx context.Context, p Post, preview bool) (string, error) {
	ctx, cancel := context.WithTimeout(reqCtx, 30*time.Second)
	defer cancel()
	rel := filepath.Join("content", "blog", p.File)
	stageDir, err := prepareStage(ctx, map[string][]byte{rel: []byte(p.Text)})
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stageDir)

	if preview {
		return runHugoPreview(ctx, stageDir, p.URL)
	}
	if err := runHugo(ctx, stageDir, false); err != nil {
		return "", err
	}
	targetRel := filepath.Join(filepath.FromSlash(strings.TrimPrefix(p.URL, "/")), "index.html")
	builtPublic := filepath.Join(stageDir, "public")
	if _, err := os.Stat(filepath.Join(builtPublic, targetRel)); err != nil {
		return "", fmt.Errorf("未生成目标页面，请检查日期、短链和 draft 字段")
	}

	dest, err := safeBlogPath(cfg.SiteDir, p.File)
	if err != nil {
		return "", err
	}
	old, err := os.ReadFile(dest)
	missing := os.IsNotExist(err)
	if (err != nil && !missing) || digest(old) != p.Base {
		return "", fmt.Errorf("文件已变化")
	}

	releaseName, releasePath, err := moveBuiltToRelease(builtPublic, cfg.ReleasesDir)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(filepath.Join(releasePath, targetRel)); err != nil {
		os.RemoveAll(releasePath)
		return "", fmt.Errorf("发布目录校验失败，未找到目标页面")
	}

	if err := atomicWriteFile(dest, []byte(p.Text), 0644); err != nil {
		os.RemoveAll(releasePath)
		return "", err
	}
	restoreSource := func() {
		if missing {
			os.Remove(dest)
			invalidateMDCache(dest)
		} else if err := atomicWriteFile(dest, old, 0644); err != nil {
			log.Printf("rollback source file failed: %v", err)
		}
	}

	rollbackLinks, err := switchReleaseLinks(cfg.ReleasesDir, releaseName, cfg.PublicDir)
	if err != nil {
		restoreSource()
		return "", err
	}
	if _, err := db.Exec("DELETE FROM drafts WHERE file=?", p.File); err != nil {
		rollbackLinks()
		restoreSource()
		return "", err
	}
	pruneOldReleases(cfg.ReleasesDir, keepReleases)
	enforceDBPermissions(cfg.DataDir)
	return "", nil
}

func publishStagedChanges(reqCtx context.Context, files []diskFileChange, commitDB func() error) error {
	ctx, cancel := context.WithTimeout(reqCtx, 30*time.Second)
	defer cancel()
	overlays := make(map[string][]byte, len(files))
	for _, f := range files {
		rel := filepath.Join("content", "blog", f.file)
		if f.remove {
			overlays[rel] = nil
		} else {
			overlays[rel] = f.newBytes
		}
	}
	stageDir, err := prepareStage(ctx, overlays)
	if err != nil {
		return err
	}
	defer os.RemoveAll(stageDir)

	if err := runHugo(ctx, stageDir, false); err != nil {
		return err
	}
	builtPublic := filepath.Join(stageDir, "public")
	if _, err := os.Stat(filepath.Join(builtPublic, "index.html")); err != nil {
		return fmt.Errorf("未生成站点首页")
	}
	releaseName, releasePath, err := moveBuiltToRelease(builtPublic, cfg.ReleasesDir)
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(releasePath, "index.html")); err != nil {
		os.RemoveAll(releasePath)
		return fmt.Errorf("发布目录校验失败")
	}

	writtenCount := 0
	rollbackDisk := func() {
		for i := writtenCount - 1; i >= 0; i-- {
			c := files[i]
			if err := atomicWriteFile(c.dest, c.oldBytes, 0644); err != nil {
				log.Printf("rollback file failed for %s: %v", c.file, err)
			}
		}
	}
	for _, f := range files {
		if f.remove {
			if err := os.Remove(f.dest); err != nil && !os.IsNotExist(err) {
				rollbackDisk()
				os.RemoveAll(releasePath)
				return fmt.Errorf("删除文章失败: %s", f.file)
			}
			invalidateMDCache(f.dest)
		} else {
			if err := atomicWriteFile(f.dest, f.newBytes, 0644); err != nil {
				rollbackDisk()
				os.RemoveAll(releasePath)
				return fmt.Errorf("写入文章失败: %s", f.file)
			}
		}
		writtenCount++
	}

	rollbackLinks, err := switchReleaseLinks(cfg.ReleasesDir, releaseName, cfg.PublicDir)
	if err != nil {
		rollbackDisk()
		return err
	}
	if commitDB != nil {
		if err := commitDB(); err != nil {
			rollbackLinks()
			rollbackDisk()
			return err
		}
	}
	pruneOldReleases(cfg.ReleasesDir, keepReleases)
	enforceDBPermissions(cfg.DataDir)
	return nil
}

func buildSite(reqCtx context.Context) error {
	return publishStagedChanges(reqCtx, nil, nil)
}

func formatReleaseTime(releasesDir, name string) string {
	// Expected format: release-YYYYMMDD-HHMMSS-... (UTC)
	trimmed := strings.TrimPrefix(name, "release-")
	if len(trimmed) >= 15 && trimmed[8] == '-' {
		if t, err := time.ParseInLocation("20060102-150405", trimmed[:15], time.UTC); err == nil {
			return t.In(time.Local).Format("2006-01-02 15:04:05")
		}
	}
	if info, err := os.Stat(filepath.Join(releasesDir, name)); err == nil {
		return info.ModTime().In(time.Local).Format("2006-01-02 15:04:05")
	}
	return ""
}

func listReleaseInfos(releasesDir string) ([]ReleaseInfo, error) {
	names, err := listReleases(releasesDir)
	if err != nil {
		return nil, err
	}
	currentTarget := ""
	if target, err := os.Readlink(filepath.Join(releasesDir, "current")); err == nil {
		currentTarget = filepath.Base(filepath.Clean(target))
	}
	out := make([]ReleaseInfo, 0, len(names))
	for i := len(names) - 1; i >= 0; i-- {
		name := names[i]
		out = append(out, ReleaseInfo{
			Name:    name,
			Time:    formatReleaseTime(releasesDir, name),
			Current: name == currentTarget,
		})
	}
	return out, nil
}

func rollbackRelease(releasesDir, releaseName, publicDir string) error {
	if !validReleaseName.MatchString(releaseName) {
		return fmt.Errorf("无效的版本名称")
	}
	releasesReal, err := filepath.EvalSymlinks(releasesDir)
	if err != nil {
		return fmt.Errorf("读取发布目录失败")
	}
	releasesReal = filepath.Clean(releasesReal)
	target := filepath.Join(releasesReal, releaseName)
	if !isSubpath(releasesReal, target) {
		return fmt.Errorf("无效的版本路径")
	}
	linfo, err := os.Lstat(target)
	if err != nil || !linfo.IsDir() || linfo.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("目标版本不存在")
	}
	if _, err := os.Stat(filepath.Join(target, "index.html")); err != nil {
		return fmt.Errorf("目标版本缺少首页文件")
	}
	currentPath := filepath.Join(releasesReal, "current")
	prevTarget, prevErr := os.Readlink(currentPath)
	hadPrevCurrent := prevErr == nil
	if prevErr != nil && !os.IsNotExist(prevErr) {
		return fmt.Errorf("读取当前版本失败")
	}
	if hadPrevCurrent && filepath.Base(filepath.Clean(prevTarget)) == releaseName {
		return fmt.Errorf("当前已处于该版本")
	}
	if err := atomicSwitchSymlink(currentPath, releaseName); err != nil {
		return fmt.Errorf("切换版本失败")
	}
	if filepath.Clean(publicDir) != filepath.Clean(currentPath) {
		pinfo, perr := os.Lstat(publicDir)
		switch {
		case os.IsNotExist(perr):
			linkTarget := currentPath
			if relTarget, err := filepath.Rel(filepath.Dir(publicDir), currentPath); err == nil {
				linkTarget = relTarget
			}
			if err := atomicSwitchSymlink(publicDir, linkTarget); err != nil {
				if hadPrevCurrent {
					_ = atomicSwitchSymlink(currentPath, prevTarget)
				} else {
					_ = os.Remove(currentPath)
				}
				return fmt.Errorf("更新发布链接失败")
			}
		case perr == nil && pinfo.Mode()&os.ModeSymlink != 0:
			prevPublicTarget, _ := os.Readlink(publicDir)
			linkTarget := currentPath
			if relTarget, err := filepath.Rel(filepath.Dir(publicDir), currentPath); err == nil {
				linkTarget = relTarget
			}
			if prevPublicTarget != linkTarget {
				if err := atomicSwitchSymlink(publicDir, linkTarget); err != nil {
					if hadPrevCurrent {
						_ = atomicSwitchSymlink(currentPath, prevTarget)
					} else {
						_ = os.Remove(currentPath)
					}
					return fmt.Errorf("更新发布链接失败")
				}
			}
		}
	}
	return nil
}
