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
	"sort"
	"strings"
	"time"
)

const keepReleases = 3

var afterReleaseSwitchHook func(releasePath string) error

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

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".write-tmp-*")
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
	return os.Chmod(path, perm)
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

func build(reqCtx context.Context, p Post, preview bool) (string, error) {
	ctx, cancel := context.WithTimeout(reqCtx, 30*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return "", fmt.Errorf("构建已取消或超时")
	}
	if err := checkNoSymlinkEscape(cfg.SiteDir); err != nil {
		return "", fmt.Errorf("站点目录存在不安全的符号链接")
	}
	stageDir, err := os.MkdirTemp(cfg.ReleasesDir, ".stage-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stageDir)
	if err := os.CopyFS(stageDir, os.DirFS(cfg.SiteDir)); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", fmt.Errorf("构建已取消或超时")
	}
	rel := filepath.Join("content", "blog", p.File)
	if err := os.WriteFile(filepath.Join(stageDir, rel), []byte(p.Text), 0644); err != nil {
		return "", err
	}
	args := []string{"--gc", "--minify", "--cleanDestinationDir", "--destination", "public"}
	if preview {
		args = append(args, "-D", "-F")
	}
	cmd := exec.CommandContext(ctx, cfg.HugoBinary, args...)
	cmd.Dir = stageDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		log.Print(string(out))
		return "", fmt.Errorf("Hugo 构建失败，请检查文章或构建日志")
	}
	targetRel := filepath.Join(filepath.FromSlash(strings.TrimPrefix(p.URL, "/")), "index.html")
	builtPublic := filepath.Join(stageDir, "public")
	page, err := os.ReadFile(filepath.Join(builtPublic, targetRel))
	if err != nil {
		return "", fmt.Errorf("未生成目标页面，请检查日期、短链和 draft 字段")
	}
	if preview {
		return string(page), nil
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

	releaseName, releasePath, err := allocateReleaseDir(cfg.ReleasesDir)
	if err != nil {
		return "", err
	}
	if err := copyDirReadable(builtPublic, releasePath); err != nil {
		os.RemoveAll(releasePath)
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

	currentPath := filepath.Join(cfg.ReleasesDir, "current")
	prevTarget, prevErr := os.Readlink(currentPath)
	hadPrevCurrent := prevErr == nil
	if prevErr != nil && !os.IsNotExist(prevErr) {
		if missing {
			os.Remove(dest)
		} else {
			atomicWriteFile(dest, old, 0644)
		}
		os.RemoveAll(releasePath)
		return "", prevErr
	}

	var (
		changedPublic    bool
		hadPrevPublic    bool
		prevPublicTarget string
	)
	rollback := func() {
		if changedPublic {
			if hadPrevPublic {
				if err := atomicSwitchSymlink(cfg.PublicDir, prevPublicTarget); err != nil {
					log.Printf("rollback public link failed: %v", err)
				}
			} else {
				os.Remove(cfg.PublicDir)
			}
		}
		if hadPrevCurrent {
			if err := atomicSwitchSymlink(currentPath, prevTarget); err != nil {
				log.Printf("rollback current link failed: %v", err)
			}
		} else {
			os.Remove(currentPath)
		}
		if missing {
			os.Remove(dest)
		} else {
			if err := atomicWriteFile(dest, old, 0644); err != nil {
				log.Printf("rollback source file failed: %v", err)
			}
		}
		os.RemoveAll(releasePath)
	}

	if err := atomicSwitchSymlink(currentPath, releaseName); err != nil {
		rollback()
		return "", err
	}

	if filepath.Clean(cfg.PublicDir) != filepath.Clean(currentPath) {
		linfo, lerr := os.Lstat(cfg.PublicDir)
		switch {
		case os.IsNotExist(lerr):
			linkTarget := currentPath
			if relTarget, err := filepath.Rel(filepath.Dir(cfg.PublicDir), currentPath); err == nil {
				linkTarget = relTarget
			}
			if err := atomicSwitchSymlink(cfg.PublicDir, linkTarget); err != nil {
				rollback()
				return "", err
			}
			changedPublic = true
		case lerr == nil && linfo.Mode()&os.ModeSymlink != 0:
			prevPublicTarget, _ = os.Readlink(cfg.PublicDir)
			hadPrevPublic = true
			linkTarget := currentPath
			if relTarget, err := filepath.Rel(filepath.Dir(cfg.PublicDir), currentPath); err == nil {
				linkTarget = relTarget
			}
			if prevPublicTarget != linkTarget {
				if err := atomicSwitchSymlink(cfg.PublicDir, linkTarget); err != nil {
					rollback()
					return "", err
				}
				changedPublic = true
			}
		case lerr == nil:
			log.Printf("PUBLIC_DIR %s is a non-symlink directory; leaving it untouched while RELEASES_DIR/current points to %s", cfg.PublicDir, releaseName)
		default:
			rollback()
			return "", lerr
		}
	}

	if afterReleaseSwitchHook != nil {
		if err := afterReleaseSwitchHook(releasePath); err != nil {
			rollback()
			return "", err
		}
	}
	if _, err := db.Exec("DELETE FROM drafts WHERE file=?", p.File); err != nil {
		rollback()
		return "", err
	}
	pruneOldReleases(cfg.ReleasesDir, keepReleases)
	enforceDBPermissions(cfg.DataDir)
	return "", nil
}

func buildSite(reqCtx context.Context) error {
	ctx, cancel := context.WithTimeout(reqCtx, 30*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("构建已取消或超时")
	}
	if err := checkNoSymlinkEscape(cfg.SiteDir); err != nil {
		return fmt.Errorf("站点目录存在不安全的符号链接")
	}
	stageDir, err := os.MkdirTemp(cfg.ReleasesDir, ".stage-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stageDir)
	if err := os.CopyFS(stageDir, os.DirFS(cfg.SiteDir)); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("构建已取消或超时")
	}
	cmd := exec.CommandContext(ctx, cfg.HugoBinary, "--gc", "--minify", "--cleanDestinationDir", "--destination", "public")
	cmd.Dir = stageDir
	if out, err := cmd.CombinedOutput(); err != nil {
		log.Print(string(out))
		return fmt.Errorf("Hugo 构建失败，请检查文章或构建日志")
	}
	builtPublic := filepath.Join(stageDir, "public")
	if _, err := os.Stat(filepath.Join(builtPublic, "index.html")); err != nil {
		return fmt.Errorf("未生成站点首页")
	}
	releaseName, releasePath, err := allocateReleaseDir(cfg.ReleasesDir)
	if err != nil {
		return err
	}
	if err := copyDirReadable(builtPublic, releasePath); err != nil {
		os.RemoveAll(releasePath)
		return err
	}
	if _, err := os.Stat(filepath.Join(releasePath, "index.html")); err != nil {
		os.RemoveAll(releasePath)
		return fmt.Errorf("发布目录校验失败")
	}

	currentPath := filepath.Join(cfg.ReleasesDir, "current")
	prevTarget, prevErr := os.Readlink(currentPath)
	hadPrevCurrent := prevErr == nil
	if prevErr != nil && !os.IsNotExist(prevErr) {
		os.RemoveAll(releasePath)
		return prevErr
	}

	var (
		changedPublic    bool
		hadPrevPublic    bool
		prevPublicTarget string
	)
	rollback := func() {
		if changedPublic {
			if hadPrevPublic {
				if err := atomicSwitchSymlink(cfg.PublicDir, prevPublicTarget); err != nil {
					log.Printf("rollback public link failed: %v", err)
				}
			} else {
				os.Remove(cfg.PublicDir)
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
		return err
	}
	if filepath.Clean(cfg.PublicDir) != filepath.Clean(currentPath) {
		linfo, lerr := os.Lstat(cfg.PublicDir)
		switch {
		case os.IsNotExist(lerr):
			linkTarget := currentPath
			if relTarget, err := filepath.Rel(filepath.Dir(cfg.PublicDir), currentPath); err == nil {
				linkTarget = relTarget
			}
			if err := atomicSwitchSymlink(cfg.PublicDir, linkTarget); err != nil {
				rollback()
				return err
			}
			changedPublic = true
		case lerr == nil && linfo.Mode()&os.ModeSymlink != 0:
			prevPublicTarget, _ = os.Readlink(cfg.PublicDir)
			hadPrevPublic = true
			linkTarget := currentPath
			if relTarget, err := filepath.Rel(filepath.Dir(cfg.PublicDir), currentPath); err == nil {
				linkTarget = relTarget
			}
			if prevPublicTarget != linkTarget {
				if err := atomicSwitchSymlink(cfg.PublicDir, linkTarget); err != nil {
					rollback()
					return err
				}
				changedPublic = true
			}
		case lerr == nil:
			log.Printf("PUBLIC_DIR %s is a non-symlink directory; leaving it untouched while RELEASES_DIR/current points to %s", cfg.PublicDir, releaseName)
		default:
			rollback()
			return lerr
		}
	}
	if afterReleaseSwitchHook != nil {
		if err := afterReleaseSwitchHook(releasePath); err != nil {
			rollback()
			return err
		}
	}
	pruneOldReleases(cfg.ReleasesDir, keepReleases)
	enforceDBPermissions(cfg.DataDir)
	return nil
}
