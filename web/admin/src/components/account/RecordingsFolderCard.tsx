import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowUp, Folder } from 'lucide-react'
import { browseServerFolders, getRecordingsFolder } from '@/api/cameras'
import { updateSetting } from '@/api/settings'
import { Button, Card, CardHeader, Dialog, List, ListItem, Spinner, toast } from '@/components/ui'
import { errorMessage } from '@/lib/errors'
import { formatBytes } from '@/lib/format'
import { childPath } from '@/lib/serverPath'

const RECORDINGS_DIR_KEY = 'cameras.recordings_dir'
const folderKey = (hh: string) => ['recordings-folder', hh]

/**
 * RecordingsFolderCard is where camera clips are saved on the Jarvis server (docs/cc/porch-feed.md
 * D6, item 234): the household's Recordings folder, its free space, and a folder picker that
 * browses the server's folders. A path on the server, so superusers only (cc checks).
 */
export default function RecordingsFolderCard({ hh }: { hh: string }) {
  const folder = useQuery({ queryKey: folderKey(hh), queryFn: () => getRecordingsFolder(hh) })
  const [picking, setPicking] = useState(false)
  const f = folder.data
  return (
    <Card as="section" aria-labelledby="recordings-folder" className="space-y-3">
      <CardHeader
        id="recordings-folder"
        title="Recordings folder"
        description="Where clips from camera areas marked Record clips are saved on the Jarvis server. Jarvis saves clips only; it never records all the time."
        actions={
          <Button size="sm" variant="secondary" disabled={!f} onClick={() => setPicking(true)}>
            Change…
          </Button>
        }
      />
      {folder.isError && (
        <p role="alert" className="text-small text-danger">
          {errorMessage(folder.error, "Couldn't read the Recordings folder")}
        </p>
      )}
      {f && (
        <div className="space-y-1">
          <p className="break-all font-mono text-body text-text">{f.path || 'Not set'}</p>
          <p className="text-small text-text-muted">
            {f.path === f.default ? 'The default, in jarvisd’s data folder. ' : ''}
            {f.free_bytes > 0 && `${formatBytes(f.free_bytes)} free.`}
          </p>
        </div>
      )}
      <p className="text-small text-text-muted">Moving the folder doesn’t move clips already saved; they stay where they are until they expire.</p>
      {picking && <FolderPicker hh={hh} onClose={() => setPicking(false)} />}
    </Card>
  )
}

function FolderPicker({ hh, onClose }: { hh: string; onClose: () => void }) {
  const qc = useQueryClient()
  const [path, setPath] = useState<string | undefined>(undefined) // undefined: start at the current folder
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const at = useQuery({ queryKey: ['server-folders', hh, path ?? ''], queryFn: () => browseServerFolders(hh, path) })
  const cur = at.data

  async function choose() {
    if (!cur) return
    setBusy(true)
    setError('')
    try {
      await updateSetting('cc', RECORDINGS_DIR_KEY, cur.path, hh) // cc checks again that jarvisd can write there
      await qc.invalidateQueries({ queryKey: folderKey(hh) })
      toast.success('Recordings folder changed')
      onClose()
    } catch (err) {
      setError(errorMessage(err, "Couldn't change the Recordings folder"))
    } finally {
      setBusy(false)
    }
  }

  function go(p: string) {
    setError('')
    setPath(p)
  }

  return (
    <Dialog
      open
      variant="sheet"
      onClose={onClose}
      dismissible={!busy}
      title="Choose the Recordings folder"
      description="Folders on the Jarvis server. New clips are saved here."
      footer={
        <>
          <Button variant="ghost" disabled={busy} onClick={onClose}>
            Cancel
          </Button>
          <Button loading={busy} disabled={!cur?.writable} onClick={() => void choose()}>
            Choose this folder
          </Button>
        </>
      }
    >
      <div className="space-y-3">
        <div className="flex items-center gap-2">
          <Button
            size="sm"
            variant="ghost"
            icon={<ArrowUp size={14} aria-hidden="true" />}
            disabled={!cur?.parent}
            onClick={() => cur && go(cur.parent)}
            aria-label="Up one folder"
          />
          <p className="min-w-0 flex-1 break-all font-mono text-small text-text" aria-live="polite">
            {cur?.path ?? path ?? ''}
          </p>
        </div>
        {cur && (
          <p className={cur.writable ? 'text-small text-text-muted' : 'text-small text-danger'}>
            {cur.writable ? `Jarvis can save clips here. ${cur.free_bytes > 0 ? `${formatBytes(cur.free_bytes)} free.` : ''}` : 'Jarvis can’t save files in this folder. Pick another, or change its permissions on the server.'}
          </p>
        )}
        {at.isPending && <Spinner />}
        {at.isError && (
          <p role="alert" className="text-small text-danger">
            {errorMessage(at.error, "Couldn't open that folder")}
          </p>
        )}
        {cur && cur.dirs.length === 0 && <p className="text-small text-text-muted">No folders in here.</p>}
        {cur && cur.dirs.length > 0 && (
          <div className="max-h-72 overflow-y-auto rounded-md border border-border">
            <List label="Folders">
              {cur.dirs.map((d) => (
                <ListItem key={d} title={d} leading={<Folder size={16} aria-hidden="true" />} onClick={() => go(childPath(cur.path, d))} />
              ))}
            </List>
          </div>
        )}
        {error && (
          <p role="alert" className="text-small text-danger">
            {error}
          </p>
        )}
      </div>
    </Dialog>
  )
}
