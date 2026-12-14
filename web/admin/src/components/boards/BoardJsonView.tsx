import { useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import { boardDocument, saveBoard, type Board, type BoardCheck, type BoardDocument, type BoardDraft, type BoardTile as Tile } from '@/api/boards'
import { Button, ErrorState, PageHeader, Skeleton, Tabs } from '@/components/ui'
import { putBoardInCache } from '@/hooks/useBoards'
import { tileSpan, type TileContext } from '@/lib/boards'
import { errorMessage } from '@/lib/errors'
import { cn } from '@/lib/utils'
import BoardBuilderChat from './BoardBuilderChat'
import BoardJsonEditor from './BoardJsonEditor'
import BoardTile from './BoardTile'

type Result = { check: BoardCheck | null; error?: unknown }

/**
 * BoardJsonView is a board's JSON tab (docs/BOARDS.md Q19, Q20): the board as text with
 * today's names, checked by the server as you type, and a preview of the last version without
 * problems. Nothing changes until Save; Cancel discards.
 */
export default function BoardJsonView({ hh, board, ctx, onClose }: { hh: string; board: Board; ctx: TileContext; onClose: () => void }) {
  const qc = useQueryClient()
  const doc = useQuery({ queryKey: ['boards', hh, board.id, 'document'], queryFn: () => boardDocument(hh, board.id), retry: false, gcTime: 0, refetchOnWindowFocus: false })
  const [result, setResult] = useState<Result | null>(null)
  const [preview, setPreview] = useState<Tile[]>(board.tiles)
  const [saving, setSaving] = useState(false)
  const [replace, setReplace] = useState<{ text: string }>()
  const text = useRef<string | null>(null)
  const check = result?.check
  const ready = !!check?.ok && !!check.board

  const onResult = (c: BoardCheck | null, error?: unknown) => {
    setResult({ check: c, error })
    if (c?.ok && c.board) setPreview(c.board.tiles)
  }

  // The chat revises what the editor holds now; text that isn't a JSON object sends no board.
  const current = (): BoardDocument | null => {
    const raw = text.current ?? (doc.data ? JSON.stringify(doc.data) : null)
    if (raw == null) return null
    try {
      const v: unknown = JSON.parse(raw)
      return v && typeof v === 'object' && !Array.isArray(v) ? (v as BoardDocument) : null
    } catch {
      return null
    }
  }
  const onDraft = (d: BoardDraft) => setReplace({ text: JSON.stringify(d.document, null, 2) })

  const save = async () => {
    if (!check?.board) return
    setSaving(true)
    try {
      putBoardInCache(qc, hh, await saveBoard(hh, board.id, check.board))
      toast.success(`Saved “${check.board.name}”`)
      onClose()
    } catch (e) {
      toast.error(errorMessage(e, 'Could not save the board'))
      setSaving(false)
    }
  }

  const status = !result ? 'Checking…'
    : result.error ? `Couldn't check it: ${errorMessage(result.error)}`
    : !check ? 'Not valid JSON yet. Fix the underlined spot to see the preview.'
    : check.ok ? `No problems: ${check.board?.tiles.length ?? 0} tiles, ready to save.`
    : `${check.errors.length} problem${check.errors.length === 1 ? '' : 's'}, underlined in the text.`

  return (
    <div className="mx-auto max-w-6xl space-y-4">
      <PageHeader title={board.name} description="Ask Jarvis for changes or edit the JSON. Nothing changes until you save."
        actions={<><Button disabled={saving} onClick={onClose}>Cancel</Button><Button variant="primary" disabled={!ready} loading={saving} onClick={() => void save()}>Save</Button></>} />
      {doc.isError ? <ErrorState title="Couldn't load the board's JSON" message={errorMessage(doc.error)} onRetry={() => doc.refetch()} />
        : doc.isPending ? <Skeleton className="h-64 w-full" />
        : (
          <div className="grid gap-6 lg:grid-cols-[minmax(18rem,24rem)_minmax(0,1fr)]">
            <div className="min-w-0 lg:sticky lg:top-4 lg:self-start">
              <BoardBuilderChat hh={hh} current={current} onDraft={onDraft} />
            </div>
            <div className="min-w-0 space-y-2">
              <p role="status" className={cn('text-small', check && !check.ok ? 'text-danger' : 'text-text-muted')}>{status}</p>
              <Tabs label="Board" keepMounted tabs={[
                {
                  id: 'preview',
                  label: 'Preview',
                  content: <>
                    {check && !check.ok && <p className="mb-3 text-small text-text-muted">The last version without problems.</p>}
                    {/* The preview only shows: its tiles don't act. */}
                    <ul inert aria-label="Preview tiles" className="grid grid-cols-[repeat(auto-fill,minmax(9rem,1fr))] gap-3">
                      {preview.map((t, i) => (
                        <li key={`${i}:${t.type}:${t.ref ?? t.text ?? ''}`} className={tileSpan(t)}><BoardTile tile={t} ctx={ctx} /></li>
                      ))}
                    </ul>
                    {preview.length === 0 && <p className="text-small text-text-muted">No tiles yet.</p>}
                  </>,
                },
                {
                  id: 'json',
                  label: 'JSON',
                  content: <div className="space-y-2">
                    <BoardJsonEditor hh={hh} initial={JSON.stringify(doc.data, null, 2)} catalog={ctx} onResult={onResult}
                      onChange={(t) => { text.current = t }} replace={replace} />
                    <p className="text-small text-text-muted">
                      Tiles name what they show, like <code>{'{"device": "Lamp"}'}</code>, and add <code>"room"</code> only when two have the same name.
                      Press Ctrl+Space for names and sizes; hover a name to see what it points at.
                    </p>
                  </div>,
                },
              ]} />
            </div>
          </div>
        )}
    </div>
  )
}
