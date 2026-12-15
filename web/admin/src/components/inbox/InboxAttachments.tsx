import { useEffect, useState } from 'react'
import { Download, FileText, Loader2 } from 'lucide-react'
import { fetchAttachment } from '@/api/inbox'
import type { InboxAttachment } from '@/api/inbox'
import { Button, toast } from '@/components/ui'
import { formatBytes } from '@/lib/format'

const isMedia = (a: InboxAttachment) => a.mime.startsWith('image/') || a.mime.startsWith('video/')

// Names for files that came without one (an errand's spreadsheet).
const EXT: Record<string, string> = { 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet': 'xlsx' }

/** A file (a PDF, a spreadsheet): its name and size, and a button that saves it. Nothing loads until asked. */
function FileAttachment({ itemId, a, n }: { itemId: string; a: InboxAttachment; n: number }) {
  const [busy, setBusy] = useState(false)
  const name = a.name ?? `Attachment ${n}${EXT[a.mime] ? `.${EXT[a.mime]}` : ''}`
  const kind = name.includes('.') ? name.slice(name.lastIndexOf('.') + 1).toUpperCase() : 'File'

  async function save() {
    setBusy(true)
    try {
      const url = URL.createObjectURL(await fetchAttachment(itemId, a.id))
      const link = document.createElement('a')
      link.href = url
      link.download = name
      link.click()
      setTimeout(() => URL.revokeObjectURL(url), 1000) // after the browser took it
    } catch {
      toast.error(`Couldn't download ${name}.`)
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="flex items-center gap-3 rounded-lg border border-[var(--color-border)] px-3 py-2.5">
      <FileText size={20} aria-hidden className="shrink-0 text-[var(--color-text-muted)]" />
      <div className="min-w-0 flex-1">
        <p className="truncate text-sm font-medium" title={name}>
          {name}
        </p>
        <p className="text-small text-[var(--color-text-muted)]">
          {kind} · {formatBytes(a.size)}
        </p>
      </div>
      <Button size="sm" icon={<Download size={16} aria-hidden />} loading={busy} onClick={() => void save()} aria-label={`Download ${name}`}>
        Download
      </Button>
    </div>
  )
}

function Attachment({ itemId, a, n }: { itemId: string; a: InboxAttachment; n: number }) {
  const [url, setUrl] = useState<string | null>(null)
  const [failed, setFailed] = useState(false)

  useEffect(() => {
    let live = true
    let made: string | null = null
    fetchAttachment(itemId, a.id)
      .then((blob) => {
        if (!live) return
        made = URL.createObjectURL(blob)
        setUrl(made)
      })
      .catch(() => live && setFailed(true))
    return () => {
      live = false
      if (made) URL.revokeObjectURL(made)
    }
  }, [itemId, a.id])

  const label = `Attachment ${n}`
  const box = 'max-h-[70vh] max-w-full rounded-lg border border-[var(--color-border)]'
  if (failed)
    return (
      <p role="alert" className="text-sm text-red-500">
        Could not load {label.toLowerCase()}.
      </p>
    )
  if (!url)
    return (
      <div
        className="flex items-center justify-center rounded-lg border border-[var(--color-border)] bg-[var(--color-surface-alt)] text-[var(--color-text-muted)]"
        style={{ aspectRatio: a.width && a.height ? `${a.width} / ${a.height}` : '16 / 9', maxHeight: '70vh' }}
      >
        <Loader2 size={18} className="animate-spin" aria-label={`Loading ${label.toLowerCase()}`} />
      </div>
    )
  if (a.mime.startsWith('video/'))
    return <video src={url} controls preload="metadata" aria-label={label} className={`${box} w-full bg-black`} />
  return <img src={url} alt={label} width={a.width ?? undefined} height={a.height ?? undefined} className={`${box} h-auto`} />
}

/** InboxAttachments shows an item's images, plays its videos and offers its files to save, in order. */
export default function InboxAttachments({ itemId, attachments }: { itemId: string; attachments: InboxAttachment[] }) {
  if (!attachments.length) return null
  return (
    <section aria-label="Attachments" className="space-y-3">
      {attachments.map((a, i) =>
        isMedia(a) ? (
          <Attachment key={a.id} itemId={itemId} a={a} n={i + 1} />
        ) : (
          <FileAttachment key={a.id} itemId={itemId} a={a} n={i + 1} />
        ),
      )}
    </section>
  )
}
