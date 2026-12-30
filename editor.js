const CSP_META = `<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src data:">`

function findClosingDelimiterLine(lines, startLine, sep) {
  const isToml = sep === '+++'
  let tomlMulti = null
  let yamlBlockIndent = -1
  for (let i = startLine; i < lines.length; i++) {
    const line = lines[i]
    if (isToml) {
      if (tomlMulti === null && line === sep) return i
      let j = 0
      while (j < line.length) {
        if (tomlMulti !== null) {
          if (tomlMulti === '"""' && line[j] === '\\') {
            j += 2
            continue
          }
          if (line.startsWith(tomlMulti, j)) {
            tomlMulti = null
            j += 3
            continue
          }
          j++
          continue
        }
        const ch = line[j]
        if (ch === '#') break
        if (line.startsWith('"""', j)) {
          tomlMulti = '"""'
          j += 3
          continue
        }
        if (line.startsWith("'''", j)) {
          tomlMulti = "'''"
          j += 3
          continue
        }
        if (ch === '"') {
          j++
          while (j < line.length) {
            if (line[j] === '\\') {
              j += 2
              continue
            }
            if (line[j] === '"') {
              j++
              break
            }
            j++
          }
          continue
        }
        if (ch === "'") {
          j++
          while (j < line.length && line[j] !== "'") j++
          j++
          continue
        }
        j++
      }
    } else {
      if (yamlBlockIndent >= 0) {
        if (/^\s*$/.test(line)) continue
        const indent = line.match(/^ */)[0].length
        if (indent > yamlBlockIndent) continue
        yamlBlockIndent = -1
      }
      if (line === sep) return i
      if (/^[^\s#][^:]*:\s*[|>][+-]?\d*\s*(?:#.*)?$/.test(line)) {
        yamlBlockIndent = line.match(/^ */)[0].length
      }
    }
  }
  return -1
}

export function splitFrontmatter(text) {
  const bom = text.startsWith('\uFEFF') ? '\uFEFF' : ''
  const withoutBom = bom ? text.slice(1) : text
  const nl = withoutBom.match(/\r?\n/)?.[0] || '\n'
  const lineTokens = withoutBom.match(/[^\r\n]*\r?\n|[^\r\n]+/g) || []
  const lfLines = lineTokens.map(t => t.replace(/\r?\n$/, ''))

  let hasFront = false
  let endLine = -1
  if (lfLines.length >= 2) {
    const sep = lfLines[0]
    if ((sep === '+++' || sep === '---') && /\r?\n$/.test(lineTokens[0])) {
      endLine = findClosingDelimiterLine(lfLines, 1, sep)
      if (endLine >= 1) hasFront = true
    }
  }

  if (!hasFront) {
    return {
      bom,
      nl,
      hasFront: false,
      hadTrailingNl: false,
      rawFront: '',
      frontEdit: '',
      originalFrontEdit: '',
      rawBody: withoutBom,
      bodyStart: withoutBom.replaceAll('\r\n', '\n')
    }
  }

  const rawFront = lineTokens.slice(0, endLine + 1).join('')
  const rawBody = lineTokens.slice(endLine + 1).join('')
  const hadTrailingNl = /\r?\n$/.test(rawFront)
  const frontLf = rawFront.replaceAll('\r\n', '\n')
  const frontEdit = hadTrailingNl ? frontLf.slice(0, -1) : frontLf
  return {
    bom,
    nl,
    hasFront: true,
    hadTrailingNl,
    rawFront: bom + rawFront,
    frontEdit,
    originalFrontEdit: frontEdit,
    rawBody,
    bodyStart: rawBody.replaceAll('\r\n', '\n')
  }
}

export function assembleBody(parts, frontEdit, docText) {
  if (!parts) return docText
  let frontOut
  if (frontEdit === parts.originalFrontEdit) {
    frontOut = parts.rawFront
  } else if (frontEdit === '') {
    frontOut = ''
  } else {
    const withEnd = parts.hadTrailingNl ? frontEdit + '\n' : frontEdit
    frontOut = (parts.bom || '') + withEnd.replaceAll('\n', parts.nl)
  }
  const bodyOut = docText === parts.bodyStart ? parts.rawBody : docText.replaceAll('\n', parts.nl)
  if (frontOut && !/\r?\n$/.test(frontOut) && bodyOut) {
    return frontOut + parts.nl + bodyOut
  }
  return frontOut + bodyOut
}

function findBracketEnd(lines, startLine, startCol, endLine, isToml) {
  let depth = 0
  let quote = null
  for (let i = startLine; i < endLine; i++) {
    const line = lines[i]
    let j = i === startLine ? startCol : 0
    while (j < line.length) {
      if (quote !== null) {
        if (quote === '"""' || quote === "'''") {
          if (quote === '"""' && line[j] === '\\') {
            j += 2
            continue
          }
          if (line.startsWith(quote, j)) {
            quote = null
            j += 3
            continue
          }
          j++
          continue
        }
        if (quote === '"' && line[j] === '\\') {
          j += 2
          continue
        }
        if (quote === "'" && !isToml && line[j] === "'" && line[j + 1] === "'") {
          j += 2
          continue
        }
        if (line[j] === quote) {
          quote = null
        }
        j++
        continue
      }
      const ch = line[j]
      if (ch === '#') break
      if (isToml && line.startsWith('"""', j)) {
        quote = '"""'
        j += 3
        continue
      }
      if (isToml && line.startsWith("'''", j)) {
        quote = "'''"
        j += 3
        continue
      }
      if (ch === '"' || ch === "'") {
        quote = ch
        j++
        continue
      }
      if (ch === '[') {
        depth++
      } else if (ch === ']') {
        depth--
        if (depth === 0) return { line: i, col: j }
      }
      j++
    }
  }
  return null
}

function scanTomlLineState(line, state) {
  let j = 0
  while (j < line.length) {
    if (state.multi !== null) {
      if (state.multi === '"""' && line[j] === '\\') {
        j += 2
        continue
      }
      if (line.startsWith(state.multi, j)) {
        state.multi = null
        j += 3
        continue
      }
      j++
      continue
    }
    const ch = line[j]
    if (ch === '#') break
    if (line.startsWith('"""', j)) {
      state.multi = '"""'
      j += 3
      continue
    }
    if (line.startsWith("'''", j)) {
      state.multi = "'''"
      j += 3
      continue
    }
    if (ch === '"') {
      j++
      while (j < line.length) {
        if (line[j] === '\\') {
          j += 2
          continue
        }
        if (line[j] === '"') {
          j++
          break
        }
        j++
      }
      continue
    }
    if (ch === "'") {
      j++
      while (j < line.length && line[j] !== "'") j++
      j++
      continue
    }
    if (ch === '[') state.bracketDepth++
    else if (ch === ']' && state.bracketDepth > 0) state.bracketDepth--
    j++
  }
}

export function withTags(frontEdit, tags) {
  const trailingNl = frontEdit.endsWith('\n')
  const normalized = frontEdit.replaceAll('\r\n', '\n')
  const toml = normalized.startsWith('+++\n')
  if (!toml && !normalized.startsWith('---\n')) {
    throw Error('请先在属性中检查文章头部。')
  }
  const sep = toml ? '+++' : '---'
  const lines = (trailingNl ? normalized.slice(0, -1) : normalized).split('\n')
  const end = findClosingDelimiterLine(lines, 1, sep)
  if (end < 0) throw Error('请先补全文章属性。')

  const value = JSON.stringify(tags)
  let found = false
  const tomlState = { multi: null, bracketDepth: 0 }
  let yamlBlockIndent = -1

  for (let i = 1; i < end; i++) {
    const line = lines[i]
    if (toml) {
      if (tomlState.multi === null && tomlState.bracketDepth === 0) {
        if (/^\s*\[/.test(line)) break
        const prefix = line.match(/^\s*(?:tags|"tags"|'tags')\s*=\s*/i)
        if (!prefix) {
          scanTomlLineState(line, tomlState)
          continue
        }
        found = true
        const rest = line.slice(prefix[0].length)
        if (!rest.startsWith('[')) {
          throw Error('请在属性中将 tags 改为数组格式。')
        }
        const close = findBracketEnd(lines, i, prefix[0].length, end, true)
        if (!close) throw Error('请先检查 tags 数组。')
        const after = lines[close.line].slice(close.col + 1)
        if (!/^\s*(?:#.*)?$/.test(after)) throw Error('请先检查 tags 数组。')
        const keyPrefix = prefix[0].endsWith(' ') ? prefix[0] : prefix[0] + ' '
        lines.splice(i, close.line - i + 1, keyPrefix + value + after)
        break
      }
      scanTomlLineState(line, tomlState)
    } else {
      if (yamlBlockIndent >= 0) {
        if (/^\s*$/.test(line)) continue
        const indent = line.match(/^ */)[0].length
        if (indent > yamlBlockIndent) continue
        yamlBlockIndent = -1
      }
      const prefix = line.match(/^(?:tags|"tags"|'tags')\s*:\s*/i)
      if (!prefix) {
        if (/^[^\s#][^:]*:\s*[|>][+-]?\d*\s*(?:#.*)?$/.test(line)) {
          yamlBlockIndent = line.match(/^ */)[0].length
        }
        continue
      }
      found = true
      const rest = line.slice(prefix[0].length)
      let stop = i
      let comment = ''
      if (rest.startsWith('[')) {
        const close = findBracketEnd(lines, i, prefix[0].length, end, false)
        if (!close) throw Error('请先检查 tags 数组。')
        const after = lines[close.line].slice(close.col + 1)
        if (!/^\s*(?:#.*)?$/.test(after)) throw Error('请先检查 tags 数组。')
        stop = close.line
        comment = after.startsWith('#') ? ' ' + after : after
      } else if (/^(?:#.*)?$/.test(rest)) {
        comment = rest ? ' ' + rest : ''
        let sawItem = false
        let itemIndent = -1
        for (let j = i + 1; j < end; j++) {
          const nextLine = lines[j]
          if (/^\s*$/.test(nextLine) || /^\s*#/.test(nextLine)) {
            continue
          }
          const seqMatch = nextLine.match(/^(\s*)-(?:\s|$)/)
          if (seqMatch) {
            const indent = seqMatch[1].length
            if (!sawItem) {
              sawItem = true
              itemIndent = indent
              stop = j
            } else if (indent === itemIndent) {
              stop = j
            } else {
              break
            }
            continue
          }
          if (sawItem) {
            const indent = nextLine.match(/^ */)[0].length
            if (indent > itemIndent) {
              stop = j
              continue
            }
          }
          break
        }
      } else {
        throw Error('请在属性中将 tags 改为数组格式。')
      }
      lines.splice(i, stop - i + 1, 'tags: ' + value + comment)
      break
    }
  }

  if (!found) lines.splice(1, 0, (toml ? 'tags = ' : 'tags: ') + value)
  return lines.join('\n') + (trailingNl ? '\n' : '')
}

function lineBounds(docText, from, to) {
  const start = from > 0 ? docText.lastIndexOf('\n', from - 1) + 1 : 0
  const endPos = Math.max(from, to - 1)
  const nlIdx = docText.indexOf('\n', endPos)
  const end = nlIdx === -1 ? docText.length : nlIdx
  return { start, end }
}

export function applyTool(docText, from, to, name) {
  const linePrefixes = {
    Heading1: '# ',
    Heading2: '## ',
    Heading3: '### ',
    List: '- ',
    ListOrdered: '1. ',
    ListChecks: '- [ ] ',
    TextQuote: '> '
  }
  let text = docText.slice(from, to)
  let a = ''
  let b = ''
  let insert
  let anchor
  let head

  if (linePrefixes[name]) {
    const bounds = lineBounds(docText, from, to)
    from = bounds.start
    to = bounds.end
    const prefix = linePrefixes[name]
    const rows = docText.slice(from, to).split('\n')
    const ordered = name === 'ListOrdered'
    const remove = ordered
      ? rows.every(r => /^\d+\. /.test(r))
      : rows.every(r => r.startsWith(prefix))
    insert = rows
      .map((r, i) => {
        if (remove) return ordered ? r.replace(/^\d+\. /, '') : r.slice(prefix.length)
        const pre = ordered ? i + 1 + '. ' : prefix
        return pre + (name.startsWith('Heading') ? r.replace(/^#{1,6} /, '') : r)
      })
      .join('\n')
    anchor = head = from + insert.length
  } else {
    const tick = String.fromCharCode(96)
    const pairs = {
      Bold: ['**', '**', '粗体'],
      Italic: ['*', '*', '斜体'],
      Strikethrough: ['~~', '~~', '删除线'],
      Code: [tick, tick, '代码'],
      Link2: ['[', '](https://)', '链接文字'],
      Image: ['![', '](https://)', '图片描述'],
      SquareCode: [tick.repeat(3) + '\n', '\n' + tick.repeat(3), '代码'],
      Table2: ['', '', '| 项目 | 内容 |\n| --- | --- |\n| 示例 | 数据 |'],
      Minus: ['', '', '---'],
      FoldVertical: ['<details>\n<summary>展开查看</summary>\n\n', '\n\n</details>', '详情']
    }
    let sample
    ;[a, b, sample] = pairs[name]
    if (['Table2', 'Minus'].includes(name)) {
      from = to
      text = ''
    }
    if (['SquareCode', 'Table2', 'Minus', 'FoldVertical'].includes(name)) {
      const lineStart = from > 0 ? docText.lastIndexOf('\n', from - 1) + 1 : 0
      const beforeOnLine = docText.slice(lineStart, from)
      if (from > 0) {
        if (beforeOnLine !== '') {
          a = '\n\n' + a
        } else if (from === 1 || docText.slice(from - 2, from) !== '\n\n') {
          a = '\n' + a
        }
      }
      b += '\n\n'
    }
    text = text || sample
    insert = a + text + b
    anchor = from + a.length
    head = anchor + text.length
    if (name === 'Link2' || name === 'Image') {
      anchor = head + 2
      head = anchor + 8
    }
  }
  return { from, to, insert, anchor, head }
}

export function renderMarkdown(md, body) {
  return md
    .render(body)
    .replace(
      /<pre[\s\S]*?<\/pre>|<code[\s\S]*?<\/code>|&lt;(\/?(?:details|summary))&gt;/g,
      (match, tag) => (tag ? `<${tag}>` : match)
    )
}

export function injectPreviewCSP(html) {
  if (/<head(?:\s[^>]*)?>/i.test(html)) {
    return html.replace(/<head(?:\s[^>]*)?>/i, m => m + CSP_META)
  }
  if (/^\s*<!doctype[^>]*>/i.test(html)) {
    return html.replace(/^\s*<!doctype[^>]*>/i, m => m + CSP_META)
  }
  return CSP_META + html
}

export function sortPosts(posts) {
  return [...posts].sort((a, b) => {
    const da = a.RawDate || a.Date || ''
    const db = b.RawDate || b.Date || ''
    if (da !== db) return db.localeCompare(da)
    return (a.File || '').localeCompare(b.File || '')
  })
}

export function dedupeTags(posts, savedTags = []) {
  const seen = new Set()
  const out = []
  const push = t => {
    const trimmed = String(t || '').trim()
    if (!trimmed) return
    const key = trimmed.toLowerCase()
    if (!seen.has(key)) {
      seen.add(key)
      out.push(trimmed)
    }
  }
  for (const p of posts || []) {
    for (const t of p.Tags || []) push(t)
  }
  for (const t of savedTags || []) push(t)
  return out
}

export function countTags(posts) {
  const counts = Object.create(null)
  for (const p of posts || []) {
    const seenInPost = new Set()
    for (const t of p.Tags || []) {
      const key = String(t || '').trim().toLowerCase()
      if (key && !seenInPost.has(key)) {
        seenInPost.add(key)
        counts[key] = (counts[key] || 0) + 1
      }
    }
  }
  return counts
}

export function addTagToList(list, raw, knownTags = []) {
  const t = String(raw || '').trim()
  if (!t) return [...(list || [])]
  const low = t.toLowerCase()
  const current = [...(list || [])]
  if (current.some(x => String(x).toLowerCase() === low)) return current
  const canonical = [...(knownTags || []), ...current].find(x => String(x).toLowerCase() === low) || t
  current.push(canonical)
  return current
}

export function removeTagFromList(list, target) {
  const low = String(target || '').toLowerCase()
  return (list || []).filter(x => String(x).toLowerCase() !== low)
}

export function filterPosts(posts, tab, q, activeTag = '') {
  const needle = (q || '').trim().toLowerCase()
  const tagNeedle = (activeTag || '').toLowerCase()
  return posts.filter(p => {
    if (tab === '草稿箱' && !p.Pending && !p.Draft) return false
    if (tagNeedle && !(p.Tags || []).some(t => t.toLowerCase() === tagNeedle)) return false
    if (!needle) return true
    return [p.Title || '', p.File || '', ...(p.Tags || [])].some(field =>
      field.toLowerCase().includes(needle)
    )
  })
}

const BLOCKED_PREVIEW_TAGS = 'script,iframe,object,embed,style,link,meta,base,form,textarea,input,button,select,noscript,template,svg,math'

export function sanitizePreviewDoc(doc) {
  const body = doc?.body
  if (!body) return ''
  body.querySelectorAll(BLOCKED_PREVIEW_TAGS).forEach(n => n.remove())
  for (const el of body.querySelectorAll('*')) {
    const tag = (el.tagName || '').toLowerCase()
    for (const attr of Array.from(el.attributes || [])) {
      const name = attr.name.toLowerCase()
      const val = (attr.value || '').trim()
      if (name.startsWith('on') || name === 'srcdoc' || name === 'formaction') {
        el.removeAttribute(attr.name)
        continue
      }
      if (['href', 'src', 'xlink:href', 'action', 'poster'].includes(name)) {
        const cleaned = val.replace(/[\u0000-\u001f\u007f\s]+/g, '').toLowerCase()
        if (
          cleaned.startsWith('javascript:') ||
          cleaned.startsWith('vbscript:') ||
          (cleaned.startsWith('data:') && !(tag === 'img' && name === 'src' && /^data:image\/(png|jpe?g|gif|webp|avif);/i.test(cleaned)))
        ) {
          el.removeAttribute(attr.name)
        }
        continue
      }
      if (name === 'style' && /(?:url\s*\(|expression\s*\(|@import)/i.test(val)) {
        el.removeAttribute(attr.name)
      }
    }
  }
  return body.innerHTML || ''
}

function extractScalarComment(rest, isToml) {
  let quote = null
  for (let i = 0; i < rest.length; i++) {
    const ch = rest[i]
    if (quote !== null) {
      if (quote === '"' && ch === '\\') {
        i++
        continue
      }
      if (quote === "'" && !isToml && ch === "'" && rest[i + 1] === "'") {
        i++
        continue
      }
      if (ch === quote) quote = null
      continue
    }
    if (ch === '"' || ch === "'") {
      quote = ch
      continue
    }
    if (ch === '#' && (i === 0 || /\s/.test(rest[i - 1]))) {
      return ' ' + rest.slice(i)
    }
  }
  return ''
}

function withFrontField(frontEdit, key, formattedValue) {
  const trailingNl = frontEdit.endsWith('\n')
  const normalized = frontEdit.replaceAll('\r\n', '\n')
  const toml = normalized.startsWith('+++\n')
  if (!toml && !normalized.startsWith('---\n')) {
    throw Error('请先在属性中检查文章头部。')
  }
  const sep = toml ? '+++' : '---'
  const lines = (trailingNl ? normalized.slice(0, -1) : normalized).split('\n')
  const end = findClosingDelimiterLine(lines, 1, sep)
  if (end < 0) throw Error('请先补全文章属性。')

  const keyRe = toml
    ? new RegExp(`^\\s*(?:${key}|"${key}"|'${key}')\\s*=\\s*`, 'i')
    : new RegExp(`^(?:${key}|"${key}"|'${key}')\\s*:\\s*`, 'i')
  let found = false
  const tomlState = { multi: null, bracketDepth: 0 }
  let yamlBlockIndent = -1

  for (let i = 1; i < end; i++) {
    const line = lines[i]
    if (toml) {
      if (tomlState.multi === null && tomlState.bracketDepth === 0) {
        if (/^\s*\[/.test(line)) break
        const prefix = line.match(keyRe)
        if (!prefix) {
          scanTomlLineState(line, tomlState)
          continue
        }
        found = true
        const rest = line.slice(prefix[0].length)
        let stop = i
        let comment = ''
        if (rest.startsWith('"""') || rest.startsWith("'''")) {
          const delim = rest.slice(0, 3)
          let j = i
          let pos = prefix[0].length + 3
          let closed = false
          while (j < end) {
            const cur = lines[j]
            while (pos < cur.length) {
              if (delim === '"""' && cur[pos] === '\\') {
                pos += 2
                continue
              }
              if (cur.startsWith(delim, pos)) {
                stop = j
                comment = extractScalarComment(cur.slice(pos + 3), true)
                closed = true
                break
              }
              pos++
            }
            if (closed) break
            j++
            pos = 0
          }
          if (!closed) throw Error(`请先检查 ${key} 字段格式。`)
        } else {
          comment = extractScalarComment(rest, true)
        }
        const keyPrefix = prefix[0].endsWith(' ') ? prefix[0] : prefix[0] + ' '
        lines.splice(i, stop - i + 1, keyPrefix + formattedValue + comment)
        break
      }
      scanTomlLineState(line, tomlState)
    } else {
      if (yamlBlockIndent >= 0) {
        if (/^\s*$/.test(line)) continue
        const indent = line.match(/^ */)[0].length
        if (indent > yamlBlockIndent) continue
        yamlBlockIndent = -1
      }
      const prefix = line.match(keyRe)
      if (!prefix) {
        if (/^[^\s#][^:]*:\s*[|>][+-]?\d*\s*(?:#.*)?$/.test(line)) {
          yamlBlockIndent = line.match(/^ */)[0].length
        }
        continue
      }
      found = true
      const rest = line.slice(prefix[0].length)
      let stop = i
      let comment = ''
      if (/^[|>][+-]?\d*\s*(?:#.*)?$/.test(rest)) {
        const baseIndent = line.match(/^ */)[0].length
        for (let j = i + 1; j < end; j++) {
          const nextLine = lines[j]
          if (/^\s*$/.test(nextLine)) {
            stop = j
            continue
          }
          if (nextLine.match(/^ */)[0].length > baseIndent) {
            stop = j
            continue
          }
          break
        }
      } else {
        comment = extractScalarComment(rest, false)
      }
      lines.splice(i, stop - i + 1, `${key}: ${formattedValue}${comment}`)
      break
    }
  }

  if (!found) lines.splice(1, 0, (toml ? `${key} = ` : `${key}: `) + formattedValue)
  return lines.join('\n') + (trailingNl ? '\n' : '')
}

export function withTitle(frontEdit, title) {
  const clean = String(title ?? '').replace(/[\r\n]+/g, ' ')
  return withFrontField(frontEdit, 'title', JSON.stringify(clean))
}

export function withDraft(frontEdit, draft) {
  return withFrontField(frontEdit, 'draft', draft ? 'true' : 'false')
}

export function withDate(frontEdit, isoDate) {
  return withFrontField(frontEdit, 'date', JSON.stringify(String(isoDate || '').trim()))
}

export function parseHistoryEntry(line) {
  const raw = String(line || '')
  const parts = raw.trim().split(' · ')
  if (parts.length >= 3 && /^\d{4}-\d{2}-\d{2}\s+\d{2}:\d{2}/.test(parts[0])) {
    const time = parts[0]
    const result = parts[parts.length - 1]
    const title = parts.slice(1, -1).join(' · ')
    const kind = (result === '已发布' || result.startsWith('已更新') || result === '已删除' || result === '已回滚') ? 'ok' : 'err'
    return { time, title, result, kind }
  }
  return { time: '', title: raw, result: '', kind: 'neutral' }
}

