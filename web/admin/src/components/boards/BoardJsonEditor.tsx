import { useEffect, useRef } from 'react'
import { closeBrackets, completionKeymap } from '@codemirror/autocomplete'
import { defaultKeymap, history, historyKeymap, indentWithTab } from '@codemirror/commands'
import { lintGutter } from '@codemirror/lint'
import { EditorState } from '@codemirror/state'
import { EditorView, keymap, lineNumbers } from '@codemirror/view'
import { checkBoard, type BoardCheck } from '@/api/boards'
import { promptTheme } from '@/components/models/promptEditor'
import type { TileContext } from '@/lib/boards'
import { boardJson } from './boardJson'

interface Props {
  hh: string
  /** The text it opens with; later changes to it are ignored (the editor owns the text). */
  initial: string
  catalog: Pick<TileContext, 'devices' | 'routines' | 'rooms'>
  /** Each server check of the text; null while the text isn't a JSON object or the check failed. */
  onResult: (r: BoardCheck | null, error?: unknown) => void
  onChange?: (text: string) => void
  /** A draft to put in place of the text (Jarvis's); a new object each time. Undo brings the old text back. */
  replace?: { text: string }
}

/** BoardJsonEditor is the JSON tab's CodeMirror view (docs/BOARDS.md Q20). */
export default function BoardJsonEditor({ hh, initial, catalog, onResult, onChange, replace }: Props) {
  const host = useRef<HTMLDivElement>(null)
  const view = useRef<EditorView | null>(null)
  const latest = useRef({ catalog, onResult, onChange })
  useEffect(() => {
    latest.current = { catalog, onResult, onChange }
  })

  useEffect(() => {
    const v = new EditorView({
      parent: host.current!,
      state: EditorState.create({
        doc: initial,
        extensions: [
          lineNumbers(),
          history(),
          closeBrackets(),
          keymap.of([...completionKeymap, ...defaultKeymap, ...historyKeymap, indentWithTab]),
          EditorView.contentAttributes.of({ 'aria-label': 'Board JSON' }),
          promptTheme,
          lintGutter(),
          boardJson({
            catalog: () => latest.current.catalog,
            check: (doc) => checkBoard(hh, doc),
            onResult: (r, e) => latest.current.onResult(r, e),
          }),
          EditorView.updateListener.of((u) => {
            if (u.docChanged) latest.current.onChange?.(u.state.doc.toString())
          }),
        ],
      }),
    })
    view.current = v
    return () => {
      v.destroy()
      view.current = null
    }
    // The editor owns its text once made: `initial` seeds it only.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [hh])

  useEffect(() => {
    const v = view.current
    if (replace && v) v.dispatch({ changes: { from: 0, to: v.state.doc.length, insert: replace.text } })
  }, [replace])

  return <div ref={host} className="min-w-0" />
}
