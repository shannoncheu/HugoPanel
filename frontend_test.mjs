import test from 'node:test'
import assert from 'node:assert/strict'
import {
  splitFrontmatter,
  assembleBody,
  withTags,
  applyTool,
  renderMarkdown,
  injectPreviewCSP,
  sanitizePreviewDoc,
  sortPosts,
  dedupeTags,
  countTags,
  filterPosts,
  addTagToList,
  removeTagFromList,
  withTitle,
  withDraft,
  withDate,
  parseHistoryEntry
} from './editor.js'

test('splitFrontmatter and assembleBody handle no trailing newline after delimiter', () => {
  const text = '+++\ntitle = "A"\nurl = "/p/1/"\n+++'
  const parts = splitFrontmatter(text)
  assert.equal(parts.hasFront, true)
  assert.equal(assembleBody(parts, parts.frontEdit, ''), text)
  assert.equal(assembleBody(parts, parts.frontEdit, 'Hello world'), text + '\nHello world')
})

test('splitFrontmatter and assembleBody preserve mixed line endings and trailing spaces', () => {
  const mixed = '---\r\ntitle: "A"\r\n---\r\nline1\nline2\r\nline3'
  const parts = splitFrontmatter(mixed)
  assert.equal(parts.hasFront, true)
  assert.equal(assembleBody(parts, parts.frontEdit, parts.bodyStart), mixed)

  const editedFront = parts.frontEdit + '  \n'
  assert.equal(
    assembleBody(parts, editedFront, parts.bodyStart),
    '---\r\ntitle: "A"\r\n---  \r\n\r\nline1\nline2\r\nline3'
  )
})

test('splitFrontmatter handles empty YAML frontmatter without swallowing body', () => {
  const text = '---\n---\nHello\n---\nWorld\n'
  const parts = splitFrontmatter(text)
  assert.equal(parts.hasFront, true)
  assert.equal(parts.rawFront, '---\n---\n')
  assert.equal(parts.bodyStart, 'Hello\n---\nWorld\n')
})

test('splitFrontmatter handles BOM and CRLF', () => {
  const text = '\uFEFF+++\r\ntitle = "BOM"\r\n+++\r\nBody\r\n'
  const parts = splitFrontmatter(text)
  assert.equal(parts.hasFront, true)
  assert.equal(assembleBody(parts, parts.frontEdit, parts.bodyStart), text)
  assert.equal(
    assembleBody(parts, parts.frontEdit.replace('BOM', 'NEW'), parts.bodyStart),
    '\uFEFF+++\r\ntitle = "NEW"\r\n+++\r\nBody\r\n'
  )
})

test('withTags handles TOML multiline array with bracket in comment', () => {
  const input = '+++\ntitle = "A"\ntags = [\n  "a", # see [1]\n  "b",\n]\n+++\n'
  assert.equal(
    withTags(input, ['x']),
    '+++\ntitle = "A"\ntags = ["x"]\n+++\n'
  )
})

test('withTags handles YAML block list with comments and blank lines', () => {
  const input = '---\ntitle: A\ntags:\n  - a\n  # comment\n\n  - b\n# next section\ncustom: keep\n---\n'
  assert.equal(
    withTags(input, ['x']),
    '---\ntitle: A\ntags: ["x"]\n# next section\ncustom: keep\n---\n'
  )
})

test('withTags handles TOML multiline string and nested array before tags', () => {
  const input = '+++\ntitle = "A"\ndesc = """\n[note]\n"""\nmatrix = [\n  [1, 2]\n]\ntags = ["old"]\n+++\n'
  assert.equal(
    withTags(input, ['new']),
    '+++\ntitle = "A"\ndesc = """\n[note]\n"""\nmatrix = [\n  [1, 2]\n]\ntags = ["new"]\n+++\n'
  )
})

test('withTags canonicalizes YAML uppercase key and preserves comment spacing', () => {
  const input = '---\ntitle: A\nTags: [old] # keep [me]\n---\n'
  assert.equal(
    withTags(input, ['new']),
    '---\ntitle: A\ntags: ["new"] # keep [me]\n---\n'
  )
  assert.equal(
    withTags('---\ntitle: A\ntags: [old]#nospace\n---\n', ['new']),
    '---\ntitle: A\ntags: ["new"] #nospace\n---\n'
  )
})

test('withTags inserts missing tags when absent', () => {
  assert.equal(withTags('+++\ntitle = "A"\n+++', ['go']), '+++\ntags = ["go"]\ntitle = "A"\n+++')
  assert.equal(withTags('---\ntitle: A\n---', ['go']), '---\ntags: ["go"]\ntitle: A\n---')
})

test('applyTool toggles multi-line ordered lists cleanly', () => {
  const added = applyTool('alpha\nbeta\ngamma', 0, 17, 'ListOrdered')
  assert.equal(added.insert, '1. alpha\n2. beta\n3. gamma')

  const removed = applyTool(added.insert, 0, added.insert.length, 'ListOrdered')
  assert.equal(removed.insert, 'alpha\nbeta\ngamma')
})

test('applyTool avoids redundant leading blank lines for Table2 and Minus', () => {
  const atStart = applyTool('', 0, 0, 'Minus')
  assert.equal(atStart.insert, '---\n\n')

  const afterBlank = applyTool('hi\n\n', 4, 4, 'Table2')
  assert.equal(afterBlank.insert.startsWith('\n'), false)

  const midLine = applyTool('hello', 5, 5, 'Minus')
  assert.equal(midLine.insert, '\n\n---\n\n')
})

test('renderMarkdown restores details/summary outside code only', () => {
  const fakeMd = {
    render(text) {
      return text
    }
  }
  const input =
    '<p>&lt;details&gt;&lt;summary&gt;T&lt;/summary&gt;x&lt;/details&gt;</p>' +
    '<code>&lt;details&gt;</code>' +
    '<pre><code>&lt;summary&gt;code&lt;/summary&gt;</code></pre>'
  const out = renderMarkdown(fakeMd, input)
  assert.equal(
    out,
    '<p><details><summary>T</summary>x</details></p>' +
      '<code>&lt;details&gt;</code>' +
      '<pre><code>&lt;summary&gt;code&lt;/summary&gt;</code></pre>'
  )
})

test('injectPreviewCSP preserves doctype at start and inserts into head', () => {
  const html = '<!doctype html><html><head><title>Hi</title></head><body>ok</body></html>'
  const out = injectPreviewCSP(html)
  assert.ok(out.startsWith('<!doctype html>'))
  assert.ok(out.includes('<head><meta http-equiv="Content-Security-Policy"'))

  const noHead = '<!doctype html><p>hi</p>'
  const out2 = injectPreviewCSP(noHead)
  assert.ok(out2.startsWith('<!doctype html><meta http-equiv="Content-Security-Policy"'))
})

test('sortPosts, dedupeTags, and filterPosts work deterministically', () => {
  const posts = [
    { File: 'c.md', Title: 'Note one', Date: '2025-12-01', RawDate: '2025-12-01T10:00:00Z', Tags: ['Hugo'] },
    { File: 'a.md', Title: 'Hugo guide', Date: '2025-12-01', RawDate: '2025-12-01T10:00:00Z', Tags: ['Go'] },
    { File: 'b.md', Title: 'Later', Date: '2025-12-01', RawDate: '2025-12-01T12:00:00Z', Tags: ['hugo'], Pending: true }
  ]
  const sorted = sortPosts(posts)
  assert.deepEqual(sorted.map(p => p.File), ['b.md', 'a.md', 'c.md'])
  assert.deepEqual(dedupeTags(sorted), ['hugo', 'Go'])

  // Exact tag filter must not match title "Hugo guide"
  assert.deepEqual(filterPosts(sorted, '全部文章', '', 'hugo').map(p => p.File), ['b.md', 'c.md'])
  // Keyword search must not create cross-field matches across title/file/tag
  assert.deepEqual(filterPosts(sorted, '全部文章', 'later hugo', '').map(p => p.File), [])
  assert.deepEqual(filterPosts(sorted, '草稿箱', '', '').map(p => p.File), ['b.md'])
})

test('sanitizePreviewDoc removes blocked tags, event handlers, dangerous URLs, and unsafe styles', () => {
  function makeEl(tagName, attrs = {}) {
    const map = new Map(Object.entries(attrs))
    return {
      tagName: tagName.toUpperCase(),
      removed: false,
      get attributes() {
        return Array.from(map.entries()).map(([name, value]) => ({ name, value }))
      },
      remove() {
        this.removed = true
      },
      removeAttribute(name) {
        map.delete(name)
      },
      getAttr(name) {
        return map.get(name)
      }
    }
  }

  const scriptEl = makeEl('script')
  const iframeEl = makeEl('iframe')
  const styleEl = makeEl('style')
  const svgEl = makeEl('svg')
  const linkA = makeEl('a', { href: 'javascript:alert(1)', onclick: 'evil()', title: 'bad' })
  const linkSafe = makeEl('a', { href: 'https://example.com', style: 'text-align:center' })
  const vbLink = makeEl('a', { href: ' vb\tscript:msgbox(1)', formaction: 'https://evil.example' })
  const svgDataImg = makeEl('img', { src: 'data:image/svg+xml;base64,PHN2Zz4=', onerror: 'x()', srcdoc: '<p>x</p>' })
  const pngDataImg = makeEl('img', { src: 'data:image/png;base64,AAAA', style: 'background:url(https://evil.example/x)' })
  const exprP = makeEl('p', { style: 'width:expression(alert(1))' })
  const all = [scriptEl, iframeEl, styleEl, svgEl, linkA, linkSafe, vbLink, svgDataImg, pngDataImg, exprP]

  const doc = {
    body: {
      querySelectorAll(selector) {
        if (selector === '*') return all.filter(el => !el.removed)
        const blocked = new Set(selector.split(',').map(s => s.trim().toUpperCase()))
        return all.filter(el => !el.removed && blocked.has(el.tagName))
      },
      get innerHTML() {
        return all.filter(el => !el.removed).map(el => el.tagName).join(',')
      }
    }
  }

  const html = sanitizePreviewDoc(doc)
  assert.equal(html, 'A,A,A,IMG,IMG,P')
  assert.equal(scriptEl.removed, true)
  assert.equal(iframeEl.removed, true)
  assert.equal(styleEl.removed, true)
  assert.equal(svgEl.removed, true)

  assert.equal(linkA.getAttr('href'), undefined)
  assert.equal(linkA.getAttr('onclick'), undefined)
  assert.equal(linkA.getAttr('title'), 'bad')

  assert.equal(linkSafe.getAttr('href'), 'https://example.com')
  assert.equal(linkSafe.getAttr('style'), 'text-align:center')

  assert.equal(vbLink.getAttr('href'), undefined)
  assert.equal(vbLink.getAttr('formaction'), undefined)

  assert.equal(svgDataImg.getAttr('src'), undefined)
  assert.equal(svgDataImg.getAttr('onerror'), undefined)
  assert.equal(svgDataImg.getAttr('srcdoc'), undefined)

  assert.equal(pngDataImg.getAttr('src'), 'data:image/png;base64,AAAA')
  assert.equal(pngDataImg.getAttr('style'), undefined)

  assert.equal(exprP.getAttr('style'), undefined)
})

test('dedupeTags merges saved tags, and addTagToList/removeTagFromList work case-insensitively', () => {
  const posts = [
    { Tags: ['Hugo', 'Go'] },
    { Tags: ['hugo'] }
  ]
  assert.deepEqual(dedupeTags(posts, ['go', 'VPS', '']), ['Hugo', 'Go', 'VPS'])
  assert.deepEqual(addTagToList(['Go'], 'vps', ['VPS']), ['Go', 'VPS'])
  assert.deepEqual(addTagToList(['Go'], 'go', ['Go']), ['Go'])
  assert.deepEqual(addTagToList(['Go'], '   ', []), ['Go'])
  assert.deepEqual(removeTagFromList(['Go', 'VPS'], 'vps'), ['Go'])
  assert.deepEqual(removeTagFromList(['Go', 'VPS'], 'missing'), ['Go', 'VPS'])
})

test('applyTool handles offset 0 when document starts with newline', () => {
  const h = applyTool('\nhello', 0, 0, 'Heading1')
  assert.equal(h.from, 0)
  assert.equal(h.to, 0)
  assert.equal(h.insert, '# ')

  const m = applyTool('\nhello', 0, 0, 'Minus')
  assert.equal(m.from, 0)
  assert.equal(m.to, 0)
  assert.equal(m.insert, '---\n\n')
})

test('countTags deduplicates case-insensitively per post and across posts', () => {
  const posts = [
    { Tags: ['Go', 'go', 'Hugo'] },
    { Tags: ['hugo', 'VPS'] },
    { Tags: [' ', 'Go'] }
  ]
  const counts = countTags(posts)
  assert.equal(counts.go, 2)
  assert.equal(counts.hugo, 2)
  assert.equal(counts.vps, 1)
  assert.equal(counts[''], undefined)
})

test('parseHistoryEntry parses publish, tag update, error with separator in title, and fallback', () => {
  assert.deepEqual(
    parseHistoryEntry('2026-12-30 14:20 · 斯德哥尔摩的冬日 · 已发布'),
    { time: '2026-12-30 14:20', title: '斯德哥尔摩的冬日', result: '已发布', kind: 'ok' }
  )
  assert.deepEqual(
    parseHistoryEntry('2026-12-30 14:21 · 删除标签 #随笔 · 已更新 2 篇文章'),
    { time: '2026-12-30 14:21', title: '删除标签 #随笔', result: '已更新 2 篇文章', kind: 'ok' }
  )
  assert.deepEqual(
    parseHistoryEntry('2026-12-30 14:22 · 标题 · 副题 · 构建失败'),
    { time: '2026-12-30 14:22', title: '标题 · 副题', result: '构建失败', kind: 'err' }
  )
  assert.deepEqual(
    parseHistoryEntry('2026-12-30 14:23 · 旧文章 · 已删除'),
    { time: '2026-12-30 14:23', title: '旧文章', result: '已删除', kind: 'ok' }
  )
  assert.deepEqual(
    parseHistoryEntry('2026-12-30 14:24 · 回滚至 release-20261230-060000 · 已回滚'),
    { time: '2026-12-30 14:24', title: '回滚至 release-20261230-060000', result: '已回滚', kind: 'ok' }
  )
  assert.deepEqual(
    parseHistoryEntry('自定义构建日志'),
    { time: '', title: '自定义构建日志', result: '', kind: 'neutral' }
  )
})

test('withTitle, withDraft, and withDate update TOML and YAML safely', () => {
  const toml = '+++\ntitle = "Old" # keep\nnote = """\ndraft = true\n"""\n[params]\ntitle = "Nested"\n+++'
  assert.equal(
    withTitle(toml, 'New\nTitle'),
    '+++\ntitle = "New Title" # keep\nnote = """\ndraft = true\n"""\n[params]\ntitle = "Nested"\n+++'
  )
  assert.equal(
    withDraft(toml, false),
    '+++\ndraft = false\ntitle = "Old" # keep\nnote = """\ndraft = true\n"""\n[params]\ntitle = "Nested"\n+++'
  )
  assert.equal(
    withDate('+++\ntitle = "A"\ndate = "2020-01-01T00:00:00Z"\n+++', '2026-12-30T07:00:00Z'),
    '+++\ntitle = "A"\ndate = "2026-12-30T07:00:00Z"\n+++'
  )

  const yaml = '---\ntitle: >\n  Line 1\n  Line 2\ndraft: true # draft note\nbody_note: |\n  date: "fake"\n---'
  assert.equal(
    withTitle(yaml, 'Updated "Title"'),
    '---\ntitle: "Updated \\"Title\\""\ndraft: true # draft note\nbody_note: |\n  date: "fake"\n---'
  )
  assert.equal(
    withDraft(yaml, false),
    '---\ntitle: >\n  Line 1\n  Line 2\ndraft: false # draft note\nbody_note: |\n  date: "fake"\n---'
  )
  assert.equal(
    withDate(yaml, '2026-12-30T07:00:00Z'),
    '---\ndate: "2026-12-30T07:00:00Z"\ntitle: >\n  Line 1\n  Line 2\ndraft: true # draft note\nbody_note: |\n  date: "fake"\n---'
  )
})


