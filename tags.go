package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

func initTags() {
	if _, err := db.Exec("CREATE TABLE IF NOT EXISTS tags(name TEXT PRIMARY KEY COLLATE NOCASE)"); err != nil {
		log.Fatal(err)
	}
}

func validateTagName(raw string) (string, error) {
	tag := strings.TrimSpace(raw)
	if tag == "" {
		return "", fmt.Errorf("标签不能为空")
	}
	if utf8.RuneCountInString(tag) > 80 {
		return "", fmt.Errorf("标签长度不能超过 80 个字符")
	}
	if strings.ContainsAny(tag, "\r\n\x00") {
		return "", fmt.Errorf("标签包含非法字符")
	}
	return tag, nil
}

func savedTags() ([]string, error) {
	rows, err := db.Query("SELECT name FROM tags ORDER BY rowid ASC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func mergeTags(posts []Post, saved []string) []string {
	seen := map[string]bool{}
	out := []string{}
	add := func(t string) {
		trimmed := strings.TrimSpace(t)
		if trimmed == "" {
			return
		}
		key := strings.ToLower(trimmed)
		if !seen[key] {
			seen[key] = true
			out = append(out, trimmed)
		}
	}
	for _, p := range posts {
		for _, t := range p.Tags {
			add(t)
		}
	}
	for _, t := range saved {
		add(t)
	}
	return out
}

func allTags() ([]string, error) {
	ps, err := list()
	if err != nil {
		return nil, err
	}
	st, err := savedTags()
	if err != nil {
		return nil, err
	}
	return mergeTags(ps, st), nil
}

func containsTag(tags []string, targetLow string) bool {
	for _, t := range tags {
		if strings.ToLower(t) == targetLow {
			return true
		}
	}
	return false
}

func filterOutTag(tags []string, targetLow string) []string {
	out := make([]string, 0, len(tags))
	for _, t := range tags {
		if strings.ToLower(t) != targetLow {
			out = append(out, t)
		}
	}
	return out
}

var (
	yamlBlockRe      = regexp.MustCompile(`^[^\s#][^:]*:\s*[|>][+-]?\d*\s*(?:#.*)?$`)
	blankRe          = regexp.MustCompile(`^\s*$`)
	tomlTagsRe       = regexp.MustCompile(`(?i)^\s*(?:tags|"tags"|'tags')\s*=\s*`)
	yamlTagsRe       = regexp.MustCompile(`(?i)^(?:tags|"tags"|'tags')\s*:\s*`)
	afterCommentRe   = regexp.MustCompile(`^\s*(?:#.*)?$`)
	blankOrCommentRe = regexp.MustCompile(`^\s*(?:#.*)?$`)
	seqItemRe        = regexp.MustCompile(`^(\s*)-(?:\s|$)`)
	tomlTableRe      = regexp.MustCompile(`^\s*\[`)
)

func findClosingDelimiterLineGo(lines []string, startLine int, sep string) int {
	isToml := sep == "+++"
	tomlMulti := ""
	yamlBlockIndent := -1
	for i := startLine; i < len(lines); i++ {
		line := lines[i]
		if isToml {
			if tomlMulti == "" && line == sep {
				return i
			}
			j := 0
			for j < len(line) {
				if tomlMulti != "" {
					if tomlMulti == `"""` && line[j] == '\\' {
						j += 2
						continue
					}
					if strings.HasPrefix(line[j:], tomlMulti) {
						tomlMulti = ""
						j += 3
						continue
					}
					j++
					continue
				}
				ch := line[j]
				if ch == '#' {
					break
				}
				if strings.HasPrefix(line[j:], `"""`) {
					tomlMulti = `"""`
					j += 3
					continue
				}
				if strings.HasPrefix(line[j:], `'''`) {
					tomlMulti = `'''`
					j += 3
					continue
				}
				if ch == '"' {
					j++
					for j < len(line) {
						if line[j] == '\\' {
							j += 2
							continue
						}
						if line[j] == '"' {
							j++
							break
						}
						j++
					}
					continue
				}
				if ch == '\'' {
					j++
					for j < len(line) && line[j] != '\'' {
						j++
					}
					j++
					continue
				}
				j++
			}
		} else {
			if yamlBlockIndent >= 0 {
				if blankRe.MatchString(line) {
					continue
				}
				indent := len(line) - len(strings.TrimLeft(line, " "))
				if indent > yamlBlockIndent {
					continue
				}
				yamlBlockIndent = -1
			}
			if line == sep {
				return i
			}
			if yamlBlockRe.MatchString(line) {
				yamlBlockIndent = len(line) - len(strings.TrimLeft(line, " "))
			}
		}
	}
	return -1
}

type tomlScanState struct {
	multi        string
	bracketDepth int
}

func scanTomlLineGo(line string, state *tomlScanState) {
	j := 0
	for j < len(line) {
		if state.multi != "" {
			if state.multi == `"""` && line[j] == '\\' {
				j += 2
				continue
			}
			if strings.HasPrefix(line[j:], state.multi) {
				state.multi = ""
				j += 3
				continue
			}
			j++
			continue
		}
		ch := line[j]
		if ch == '#' {
			break
		}
		if strings.HasPrefix(line[j:], `"""`) {
			state.multi = `"""`
			j += 3
			continue
		}
		if strings.HasPrefix(line[j:], `'''`) {
			state.multi = `'''`
			j += 3
			continue
		}
		if ch == '"' {
			j++
			for j < len(line) {
				if line[j] == '\\' {
					j += 2
					continue
				}
				if line[j] == '"' {
					j++
					break
				}
				j++
			}
			continue
		}
		if ch == '\'' {
			j++
			for j < len(line) && line[j] != '\'' {
				j++
			}
			j++
			continue
		}
		if ch == '[' {
			state.bracketDepth++
		} else if ch == ']' && state.bracketDepth > 0 {
			state.bracketDepth--
		}
		j++
	}
}

func findBracketEndGo(lines []string, startLine, startCol, endLine int, isToml bool) (int, int, bool) {
	depth := 0
	quote := ""
	for i := startLine; i < endLine; i++ {
		line := lines[i]
		j := 0
		if i == startLine {
			j = startCol
		}
		for j < len(line) {
			if quote != "" {
				if quote == `"""` || quote == `'''` {
					if quote == `"""` && line[j] == '\\' {
						j += 2
						continue
					}
					if strings.HasPrefix(line[j:], quote) {
						quote = ""
						j += 3
						continue
					}
					j++
					continue
				}
				if quote == `"` && line[j] == '\\' {
					j += 2
					continue
				}
				if quote == `'` && !isToml && line[j] == '\'' && j+1 < len(line) && line[j+1] == '\'' {
					j += 2
					continue
				}
				if len(quote) == 1 && line[j] == quote[0] {
					quote = ""
				}
				j++
				continue
			}
			ch := line[j]
			if ch == '#' {
				break
			}
			if isToml && strings.HasPrefix(line[j:], `"""`) {
				quote = `"""`
				j += 3
				continue
			}
			if isToml && strings.HasPrefix(line[j:], `'''`) {
				quote = `'''`
				j += 3
				continue
			}
			if ch == '"' || ch == '\'' {
				quote = string(ch)
				j++
				continue
			}
			if ch == '[' {
				depth++
			} else if ch == ']' {
				depth--
				if depth == 0 {
					return i, j, true
				}
			}
			j++
		}
	}
	return 0, 0, false
}

func rewriteFrontmatterTags(text string, newTags []string) (string, error) {
	if newTags == nil {
		newTags = []string{}
	}
	bom := ""
	work := text
	if strings.HasPrefix(work, "\xef\xbb\xbf") {
		bom = "\xef\xbb\xbf"
		work = work[3:]
	}
	nl := "\n"
	if idx := strings.Index(work, "\n"); idx > 0 && work[idx-1] == '\r' {
		nl = "\r\n"
	}
	norm := strings.ReplaceAll(work, "\r\n", "\n")
	if len(norm) < 7 {
		return "", fmt.Errorf("需要有效的 TOML 或 YAML 头部")
	}
	sep := norm[:3]
	if (sep != "+++" && sep != "---") || norm[3] != '\n' {
		return "", fmt.Errorf("需要有效的 TOML 或 YAML 头部")
	}
	isToml := sep == "+++"

	// Split preserving exact body suffix after the closing delimiter line
	allLines := strings.Split(norm, "\n")
	endLine := findClosingDelimiterLineGo(allLines, 1, sep)
	if endLine < 1 {
		return "", fmt.Errorf("文章头部属性不完整")
	}

	// Preserve original raw body byte-for-byte
	rawWork := work
	bodyOffset := 0
	for i := 0; i <= endLine; i++ {
		if i == endLine {
			// advance past the delimiter itself (and its newline if present)
			if nlPos := strings.IndexByte(rawWork[bodyOffset:], '\n'); nlPos >= 0 {
				bodyOffset += nlPos + 1
			} else {
				bodyOffset = len(rawWork)
			}
			break
		}
		nlPos := strings.IndexByte(rawWork[bodyOffset:], '\n')
		if nlPos < 0 {
			bodyOffset = len(rawWork)
			break
		}
		bodyOffset += nlPos + 1
	}
	rawBody := rawWork[bodyOffset:]
	hadClosingNl := bodyOffset > 0 && rawWork[bodyOffset-1] == '\n'

	frontLines := append([]string(nil), allLines[:endLine+1]...)
	valBytes, err := json.Marshal(newTags)
	if err != nil {
		return "", err
	}
	value := string(valBytes)

	found := false
	state := &tomlScanState{}
	yamlBlockIndent := -1

	for i := 1; i < endLine; i++ {
		line := frontLines[i]
		if isToml {
			if state.multi == "" && state.bracketDepth == 0 {
				if tomlTableRe.MatchString(line) {
					break
				}
				loc := tomlTagsRe.FindStringIndex(line)
				if loc == nil {
					scanTomlLineGo(line, state)
					continue
				}
				found = true
				prefix := line[:loc[1]]
				rest := line[loc[1]:]
				if !strings.HasPrefix(rest, "[") {
					return "", fmt.Errorf("请在属性中将 tags 改为数组格式")
				}
				closeLine, closeCol, ok := findBracketEndGo(frontLines, i, loc[1], endLine, true)
				if !ok {
					return "", fmt.Errorf("请先检查 tags 数组")
				}
				after := frontLines[closeLine][closeCol+1:]
				if !afterCommentRe.MatchString(after) {
					return "", fmt.Errorf("请先检查 tags 数组")
				}
				if !strings.HasSuffix(prefix, " ") {
					prefix += " "
				}
				replacement := prefix + value + after
				frontLines = append(frontLines[:i], append([]string{replacement}, frontLines[closeLine+1:]...)...)
				break
			}
			scanTomlLineGo(line, state)
		} else {
			if yamlBlockIndent >= 0 {
				if strings.TrimSpace(line) == "" {
					continue
				}
				indent := len(line) - len(strings.TrimLeft(line, " "))
				if indent > yamlBlockIndent {
					continue
				}
				yamlBlockIndent = -1
			}
			loc := yamlTagsRe.FindStringIndex(line)
			if loc == nil {
				if yamlBlockRe.MatchString(line) {
					yamlBlockIndent = len(line) - len(strings.TrimLeft(line, " "))
				}
				continue
			}
			found = true
			rest := line[loc[1]:]
			stop := i
			comment := ""
			if strings.HasPrefix(rest, "[") {
				closeLine, closeCol, ok := findBracketEndGo(frontLines, i, loc[1], endLine, false)
				if !ok {
					return "", fmt.Errorf("请先检查 tags 数组")
				}
				after := frontLines[closeLine][closeCol+1:]
				if !afterCommentRe.MatchString(after) {
					return "", fmt.Errorf("请先检查 tags 数组")
				}
				stop = closeLine
				if strings.HasPrefix(after, "#") {
					comment = " " + after
				} else {
					comment = after
				}
			} else if afterCommentRe.MatchString(rest) {
				if rest != "" {
					comment = " " + rest
				}
				sawItem := false
				itemIndent := -1
				for j := i + 1; j < endLine; j++ {
					nextLine := frontLines[j]
					if blankOrCommentRe.MatchString(nextLine) {
						continue
					}
					if m := seqItemRe.FindStringSubmatch(nextLine); m != nil {
						indent := len(m[1])
						if !sawItem {
							sawItem = true
							itemIndent = indent
							stop = j
						} else if indent == itemIndent {
							stop = j
						} else {
							break
						}
						continue
					}
					if sawItem {
						indent := len(nextLine) - len(strings.TrimLeft(nextLine, " "))
						if indent > itemIndent {
							stop = j
							continue
						}
					}
					break
				}
			} else {
				return "", fmt.Errorf("请在属性中将 tags 改为数组格式")
			}
			replacement := "tags: " + value + comment
			frontLines = append(frontLines[:i], append([]string{replacement}, frontLines[stop+1:]...)...)
			break
		}
	}

	if !found {
		insertLine := "tags: " + value
		if isToml {
			insertLine = "tags = " + value
		}
		frontLines = append(frontLines[:1], append([]string{insertLine}, frontLines[1:]...)...)
	}

	frontOut := strings.Join(frontLines, "\n")
	if hadClosingNl {
		frontOut += "\n"
	}
	frontOut = bom + strings.ReplaceAll(frontOut, "\n", nl)
	if !strings.HasSuffix(frontOut, "\n") && rawBody != "" {
		frontOut += nl
	}
	out := frontOut + rawBody
	var check Post
	check.Text = out
	if err := meta(&check); err != nil {
		return "", fmt.Errorf("更新标签后文章属性无效")
	}
	return out, nil
}

func handleTagsList() ([]string, error) {
	return allTags()
}

func handleTagsAdd(rawTag string) (map[string]any, int, error) {
	tag, err := validateTagName(rawTag)
	if err != nil {
		return nil, 400, err
	}
	posts, err := list()
	if err != nil {
		return nil, 500, fmt.Errorf("读取文章失败")
	}
	st, err := savedTags()
	if err != nil {
		return nil, 500, fmt.Errorf("读取标签失败")
	}
	existing := mergeTags(posts, st)
	canonical := tag
	existed := false
	tagLow := strings.ToLower(tag)
	for _, t := range existing {
		if strings.ToLower(t) == tagLow {
			canonical = t
			existed = true
			break
		}
	}
	inSaved := false
	for _, t := range st {
		if strings.ToLower(t) == strings.ToLower(canonical) {
			inSaved = true
			break
		}
	}
	if !inSaved {
		if _, err := db.Exec("INSERT OR IGNORE INTO tags(name) VALUES(?)", canonical); err != nil {
			return nil, 500, fmt.Errorf("保存标签失败")
		}
		enforceDBPermissions(cfg.DataDir)
		st = append(st, canonical)
		if !existed {
			existing = append(existing, canonical)
		}
	}
	return map[string]any{"tag": canonical, "tags": st, "allTags": existing, "existed": existed}, 200, nil
}

func deleteTagUnicode(tx *sql.Tx, low string) error {
	rows, err := tx.Query("SELECT name FROM tags")
	if err != nil {
		return err
	}
	var toDelete []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return err
		}
		if strings.ToLower(name) == low {
			toDelete = append(toDelete, name)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, name := range toDelete {
		if _, err := tx.Exec("DELETE FROM tags WHERE name=?", name); err != nil {
			return err
		}
	}
	return nil
}

func handleTagsDelete(ctx context.Context, rawTag string) (map[string]any, int, error) {
	tag, err := validateTagName(rawTag)
	if err != nil {
		return nil, 400, err
	}
	low := strings.ToLower(tag)
	posts, err := list()
	if err != nil {
		return nil, 500, fmt.Errorf("读取文章失败")
	}
	siteReal, err := filepath.EvalSymlinks(cfg.SiteDir)
	if err != nil {
		return nil, 500, fmt.Errorf("读取站点目录失败")
	}
	siteReal = filepath.Clean(siteReal)
	blogReal, err := validatePathWithinBase(siteReal, filepath.Join(siteReal, "content", "blog"), true, true)
	if err != nil {
		return nil, 500, fmt.Errorf("读取文章目录失败")
	}
	var dm map[string]draftRow
	for _, p := range posts {
		if p.Pending {
			dm, err = loadDraftMap()
			if err != nil {
				return nil, 500, fmt.Errorf("读取草稿失败")
			}
			break
		}
	}

	type draftChange struct {
		file     string
		newBody  string
		newBase  string
		sameDisk bool
	}

	var diskChanges []diskFileChange
	diskNewBase := map[string]string{}
	var draftChanges []draftChange
	updatedFiles := map[string]bool{}

	for _, p := range posts {
		if !p.Pending && !containsTag(p.Tags, low) {
			continue
		}
		if !valid.MatchString(p.File) || p.File == "_index.md" {
			continue
		}
		dest := filepath.Join(blogReal, p.File)
		if linfo, lerr := os.Lstat(dest); lerr == nil {
			if linfo.Mode()&os.ModeSymlink != 0 {
				resolved, rerr := resolveSymlinkTarget(dest)
				if rerr != nil || !isSubpath(siteReal, resolved) {
					continue
				}
			}
		} else if !os.IsNotExist(lerr) {
			return nil, 500, fmt.Errorf("读取文章失败: %s", p.File)
		}
		if !isSubpath(blogReal, dest) {
			continue
		}

		var diskBytes []byte
		var diskExists bool
		if !p.Pending {
			diskBytes = []byte(p.Text)
			diskExists = true
		} else {
			var diskErr error
			diskBytes, diskErr = os.ReadFile(dest)
			diskExists = diskErr == nil
			if diskErr != nil && !os.IsNotExist(diskErr) {
				return nil, 500, fmt.Errorf("读取文章失败: %s", p.File)
			}
		}
		if diskExists {
			dp := Post{Text: string(diskBytes)}
			if meta(&dp) == nil && containsTag(dp.Tags, low) {
				rewritten, err := rewriteFrontmatterTags(string(diskBytes), filterOutTag(dp.Tags, low))
				if err != nil {
					return nil, 400, fmt.Errorf("文章 %s 标签格式无法自动更新：%s", p.Title, err.Error())
				}
				newBytes := []byte(rewritten)
				diskChanges = append(diskChanges, diskFileChange{
					file:     p.File,
					dest:     dest,
					oldBytes: diskBytes,
					newBytes: newBytes,
				})
				diskNewBase[p.File] = digest(newBytes)
				updatedFiles[p.File] = true
			}
		}

		if !p.Pending {
			continue
		}
		dr, hasDraft := dm[p.File]
		if !hasDraft {
			continue
		}
		newBase := dr.base
		changedDisk := false
		if nb, ok := diskNewBase[p.File]; ok && !p.Conflict {
			newBase = nb
			changedDisk = true
		}
		dp := Post{Text: dr.body}
		newBody := dr.body
		if meta(&dp) == nil && containsTag(dp.Tags, low) {
			rewritten, err := rewriteFrontmatterTags(dr.body, filterOutTag(dp.Tags, low))
			if err != nil {
				return nil, 400, fmt.Errorf("草稿 %s 标签格式无法自动更新：%s", p.Title, err.Error())
			}
			newBody = rewritten
			updatedFiles[p.File] = true
		}
		if newBody != dr.body || changedDisk {
			draftChanges = append(draftChanges, draftChange{
				file:     p.File,
				newBody:  newBody,
				newBase:  newBase,
				sameDisk: digest([]byte(newBody)) == newBase && diskExists,
			})
		}
	}

	dbFailed := false
	commitDB := func() error {
		tx, err := db.Begin()
		if err != nil {
			dbFailed = true
			return fmt.Errorf("更新数据库失败")
		}
		defer tx.Rollback()
		if err := deleteTagUnicode(tx, low); err != nil {
			dbFailed = true
			return fmt.Errorf("删除标签失败")
		}
		for _, dc := range draftChanges {
			if dc.sameDisk {
				if _, err := tx.Exec("DELETE FROM drafts WHERE file=?", dc.file); err != nil {
					dbFailed = true
					return fmt.Errorf("更新草稿失败")
				}
			} else {
				if _, err := tx.Exec("UPDATE drafts SET body=?,base=? WHERE file=?", dc.newBody, dc.newBase, dc.file); err != nil {
					dbFailed = true
					return fmt.Errorf("更新草稿失败")
				}
			}
		}
		if len(diskChanges) > 0 {
			msg := fmt.Sprintf("%s · 删除标签 #%s · 已更新 %d 篇文章", time.Now().Format("2006-01-02 15:04"), tag, len(diskChanges))
			if err := recordHistory(tx, msg); err != nil {
				dbFailed = true
				return fmt.Errorf("记录构建历史失败")
			}
		}
		if err := tx.Commit(); err != nil {
			dbFailed = true
			return fmt.Errorf("提交标签变更失败")
		}
		return nil
	}

	if len(diskChanges) > 0 && cfg.HugoBinary != "" {
		if err := publishStagedChanges(ctx, diskChanges, commitDB); err != nil {
			code := 422
			if dbFailed {
				code = 500
			}
			return nil, code, err
		}
	} else {
		writtenCount := 0
		rollbackDisk := func() {
			for i := writtenCount - 1; i >= 0; i-- {
				c := diskChanges[i]
				if err := atomicWriteFile(c.dest, c.oldBytes, 0644); err != nil {
					log.Printf("rollback tag delete failed for %s: %v", c.file, err)
				}
			}
		}
		for _, c := range diskChanges {
			if err := atomicWriteFile(c.dest, c.newBytes, 0644); err != nil {
				rollbackDisk()
				return nil, 500, fmt.Errorf("写入文章失败: %s", c.file)
			}
			writtenCount++
		}
		if err := commitDB(); err != nil {
			rollbackDisk()
			return nil, 500, err
		}
		enforceDBPermissions(cfg.DataDir)
	}

	updatedPosts, err := list()
	if err != nil {
		return nil, 500, fmt.Errorf("读取文章失败")
	}
	st, err := savedTags()
	if err != nil {
		return nil, 500, fmt.Errorf("读取标签失败")
	}
	return map[string]any{"posts": updatedPosts, "tags": st, "updated": len(updatedFiles)}, 200, nil
}

func replaceTagInList(tags []string, oldLow, newTag string) []string {
	newLow := strings.ToLower(newTag)
	seen := make(map[string]bool, len(tags))
	out := make([]string, 0, len(tags))
	for _, t := range tags {
		trimmed := strings.TrimSpace(t)
		if trimmed == "" {
			continue
		}
		k := strings.ToLower(trimmed)
		if k == oldLow {
			trimmed = newTag
			k = newLow
		}
		if !seen[k] {
			seen[k] = true
			out = append(out, trimmed)
		}
	}
	return out
}

func stringSlicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func handleTagsRename(ctx context.Context, rawOld, rawNew string) (map[string]any, int, error) {
	oldTag, err := validateTagName(rawOld)
	if err != nil {
		return nil, 400, err
	}
	newTag, err := validateTagName(rawNew)
	if err != nil {
		return nil, 400, err
	}
	if oldTag == newTag {
		return nil, 400, fmt.Errorf("新旧标签名称相同")
	}
	oldLow := strings.ToLower(oldTag)
	newLow := strings.ToLower(newTag)

	posts, err := list()
	if err != nil {
		return nil, 500, fmt.Errorf("读取文章失败")
	}
	siteReal, err := filepath.EvalSymlinks(cfg.SiteDir)
	if err != nil {
		return nil, 500, fmt.Errorf("读取站点目录失败")
	}
	siteReal = filepath.Clean(siteReal)
	blogReal, err := validatePathWithinBase(siteReal, filepath.Join(siteReal, "content", "blog"), true, true)
	if err != nil {
		return nil, 500, fmt.Errorf("读取文章目录失败")
	}
	var dm map[string]draftRow
	for _, p := range posts {
		if p.Pending {
			dm, err = loadDraftMap()
			if err != nil {
				return nil, 500, fmt.Errorf("读取草稿失败")
			}
			break
		}
	}

	type draftChange struct {
		file     string
		newBody  string
		newBase  string
		sameDisk bool
	}

	var diskChanges []diskFileChange
	diskNewBase := map[string]string{}
	var draftChanges []draftChange
	updatedFiles := map[string]bool{}

	for _, p := range posts {
		if !p.Pending && !containsTag(p.Tags, oldLow) {
			continue
		}
		if !valid.MatchString(p.File) || p.File == "_index.md" {
			continue
		}
		dest := filepath.Join(blogReal, p.File)
		if linfo, lerr := os.Lstat(dest); lerr == nil {
			if linfo.Mode()&os.ModeSymlink != 0 {
				resolved, rerr := resolveSymlinkTarget(dest)
				if rerr != nil || !isSubpath(siteReal, resolved) {
					continue
				}
			}
		} else if !os.IsNotExist(lerr) {
			return nil, 500, fmt.Errorf("读取文章失败: %s", p.File)
		}
		if !isSubpath(blogReal, dest) {
			continue
		}

		var diskBytes []byte
		var diskExists bool
		if !p.Pending {
			diskBytes = []byte(p.Text)
			diskExists = true
		} else {
			var diskErr error
			diskBytes, diskErr = os.ReadFile(dest)
			diskExists = diskErr == nil
			if diskErr != nil && !os.IsNotExist(diskErr) {
				return nil, 500, fmt.Errorf("读取文章失败: %s", p.File)
			}
		}
		if diskExists {
			dp := Post{Text: string(diskBytes)}
			if meta(&dp) == nil && containsTag(dp.Tags, oldLow) {
				nextTags := replaceTagInList(dp.Tags, oldLow, newTag)
				if !stringSlicesEqual(dp.Tags, nextTags) {
					rewritten, err := rewriteFrontmatterTags(string(diskBytes), nextTags)
					if err != nil {
						return nil, 400, fmt.Errorf("文章 %s 标签格式无法自动更新：%s", p.Title, err.Error())
					}
					newBytes := []byte(rewritten)
					diskChanges = append(diskChanges, diskFileChange{
						file:     p.File,
						dest:     dest,
						oldBytes: diskBytes,
						newBytes: newBytes,
					})
					diskNewBase[p.File] = digest(newBytes)
					updatedFiles[p.File] = true
				}
			}
		}

		if !p.Pending {
			continue
		}
		dr, hasDraft := dm[p.File]
		if !hasDraft {
			continue
		}
		newBase := dr.base
		changedDisk := false
		if nb, ok := diskNewBase[p.File]; ok && !p.Conflict {
			newBase = nb
			changedDisk = true
		}
		dp := Post{Text: dr.body}
		newBody := dr.body
		if meta(&dp) == nil && containsTag(dp.Tags, oldLow) {
			nextTags := replaceTagInList(dp.Tags, oldLow, newTag)
			if !stringSlicesEqual(dp.Tags, nextTags) {
				rewritten, err := rewriteFrontmatterTags(dr.body, nextTags)
				if err != nil {
					return nil, 400, fmt.Errorf("草稿 %s 标签格式无法自动更新：%s", p.Title, err.Error())
				}
				newBody = rewritten
				updatedFiles[p.File] = true
			}
		}
		if newBody != dr.body || changedDisk {
			draftChanges = append(draftChanges, draftChange{
				file:     p.File,
				newBody:  newBody,
				newBase:  newBase,
				sameDisk: digest([]byte(newBody)) == newBase && diskExists,
			})
		}
	}

	dbFailed := false
	commitDB := func() error {
		tx, err := db.Begin()
		if err != nil {
			dbFailed = true
			return fmt.Errorf("更新数据库失败")
		}
		defer tx.Rollback()
		if err := deleteTagUnicode(tx, oldLow); err != nil {
			dbFailed = true
			return fmt.Errorf("重命名标签失败")
		}
		if newLow != oldLow {
			if err := deleteTagUnicode(tx, newLow); err != nil {
				dbFailed = true
				return fmt.Errorf("重命名标签失败")
			}
		}
		if _, err := tx.Exec("INSERT OR IGNORE INTO tags(name) VALUES(?)", newTag); err != nil {
			dbFailed = true
			return fmt.Errorf("保存标签失败")
		}
		for _, dc := range draftChanges {
			if dc.sameDisk {
				if _, err := tx.Exec("DELETE FROM drafts WHERE file=?", dc.file); err != nil {
					dbFailed = true
					return fmt.Errorf("更新草稿失败")
				}
			} else {
				if _, err := tx.Exec("UPDATE drafts SET body=?,base=? WHERE file=?", dc.newBody, dc.newBase, dc.file); err != nil {
					dbFailed = true
					return fmt.Errorf("更新草稿失败")
				}
			}
		}
		if len(diskChanges) > 0 {
			msg := fmt.Sprintf("%s · 重命名标签 #%s → #%s · 已更新 %d 篇文章", time.Now().Format("2006-01-02 15:04"), oldTag, newTag, len(diskChanges))
			if err := recordHistory(tx, msg); err != nil {
				dbFailed = true
				return fmt.Errorf("记录构建历史失败")
			}
		}
		if err := tx.Commit(); err != nil {
			dbFailed = true
			return fmt.Errorf("提交标签变更失败")
		}
		return nil
	}

	if len(diskChanges) > 0 && cfg.HugoBinary != "" {
		if err := publishStagedChanges(ctx, diskChanges, commitDB); err != nil {
			code := 422
			if dbFailed {
				code = 500
			}
			return nil, code, err
		}
	} else {
		writtenCount := 0
		rollbackDisk := func() {
			for i := writtenCount - 1; i >= 0; i-- {
				c := diskChanges[i]
				if err := atomicWriteFile(c.dest, c.oldBytes, 0644); err != nil {
					log.Printf("rollback tag rename failed for %s: %v", c.file, err)
				}
			}
		}
		for _, c := range diskChanges {
			if err := atomicWriteFile(c.dest, c.newBytes, 0644); err != nil {
				rollbackDisk()
				return nil, 500, fmt.Errorf("写入文章失败: %s", c.file)
			}
			writtenCount++
		}
		if err := commitDB(); err != nil {
			rollbackDisk()
			return nil, 500, err
		}
		enforceDBPermissions(cfg.DataDir)
	}

	updatedPosts, err := list()
	if err != nil {
		return nil, 500, fmt.Errorf("读取文章失败")
	}
	st, err := savedTags()
	if err != nil {
		return nil, 500, fmt.Errorf("读取标签失败")
	}
	return map[string]any{"posts": updatedPosts, "tags": st, "tag": newTag, "updated": len(updatedFiles)}, 200, nil
}

