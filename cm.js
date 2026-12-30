import {EditorView, keymap, highlightActiveLine, drawSelection, dropCursor} from '@codemirror/view'
import {history, defaultKeymap, historyKeymap, undo, redo} from '@codemirror/commands'
import {syntaxHighlighting, defaultHighlightStyle, bracketMatching, indentOnInput} from '@codemirror/language'
import {markdown} from '@codemirror/lang-markdown'

const extensions = [
  drawSelection(),
  dropCursor(),
  highlightActiveLine(),
  history(),
  indentOnInput(),
  bracketMatching(),
  syntaxHighlighting(defaultHighlightStyle, {fallback: true}),
  markdown(),
  EditorView.lineWrapping,
  keymap.of([...defaultKeymap, ...historyKeymap])
]

export function createEditor(doc, parent, onChange) {
  return new EditorView({
    doc,
    parent,
    extensions: [
      ...extensions,
      EditorView.updateListener.of(u => {
        if (u.docChanged) onChange()
      }),
      // 文件拖放交由外层工作区上传处理，阻止 CodeMirror 把文件内容当文本读入。
      EditorView.domEventHandlers({
        drop(e) {
          return !!(e.dataTransfer && e.dataTransfer.files && e.dataTransfer.files.length)
        }
      })
    ]
  })
}

export {undo, redo}
