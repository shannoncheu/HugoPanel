import MarkdownIt from 'markdown-it'

export function createMarkdown() {
  const md = new MarkdownIt({html: false, linkify: false})
  md.renderer.rules.image = (tokens, i) => {
    const src = tokens[i].attrGet('src') || ''
    const alt = md.utils.escapeHtml(tokens[i].content || '')
    if (/^\/images\/[a-zA-Z0-9/_-]+\.(?:png|jpe?g|gif|webp)$/i.test(src) && !src.includes('..')) {
      return `<img src="${md.utils.escapeHtml(src)}" alt="${alt}" loading="lazy" decoding="async">`
    }
    return '〔图片 · ' + alt + '〕'
  }
  md.renderer.rules.link_open = () => '<span class="link">'
  md.renderer.rules.link_close = () => '</span>'
  return md
}
