import { useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { useQueryClient } from '@tanstack/react-query'
import { createBoard } from '@/api/boards'
import { Alert, Button, Dialog, Input } from '@/components/ui'
import { putBoardInCache } from '@/hooks/useBoards'
import { errorMessage } from '@/lib/errors'
import type { BoardNavState } from '@/pages/BoardPage'

/** NewBoardDialog names a board, makes it (Only me) and opens it empty in Arrange (Q8d). */
export default function NewBoardDialog({ hh, onClose, onCreated }: { hh: string; onClose: () => void; onCreated: () => void }) {
  const qc = useQueryClient()
  const navigate = useNavigate()
  const [name, setName] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  const save = async () => {
    setBusy(true); setError('')
    try {
      const b = await createBoard(hh, { name: name.trim(), visibility: 'private', tiles: [] })
      putBoardInCache(qc, hh, b)
      onClose(); onCreated()
      navigate(`/boards/${encodeURIComponent(b.id)}`, { state: { arrange: true, isNew: true } satisfies BoardNavState })
    } catch (e) {
      setError(errorMessage(e, 'Could not make the board'))
      setBusy(false)
    }
  }

  return (
    <Dialog open onClose={onClose} title="New board"
      footer={<><Button disabled={busy} onClick={onClose}>Cancel</Button><Button variant="primary" type="submit" form="new-board" disabled={!name.trim()} loading={busy}>Create</Button></>}>
      <form id="new-board" className="space-y-3" onSubmit={(e) => { e.preventDefault(); void save() }}>
        {error && <Alert tone="danger">{error}</Alert>}
        <Input label="Name" value={name} maxLength={60} placeholder="Bedtime" onChange={(e) => setName(e.target.value)} autoFocus />
      </form>
    </Dialog>
  )
}
