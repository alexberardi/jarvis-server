import { useState, type FormEvent } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { KeyRound } from 'lucide-react'
import { resetNodeKey } from '@/api/nodes'
import { Button, Dialog, Input, toast } from '@/components/ui'
import { errorMessage } from '@/lib/errors'

interface Props {
  nodeId: string
  /** What must be typed to confirm (keyConfirmName): the name cc checks against. */
  name: string
  online: boolean
}

/**
 * ResetKey makes a node forget the encryption key phones use for its settings (decision
 * 2026-12-06-k2-reset), for when no phone holds it any more. A household admin's (cc checks); the
 * node must be online to confirm it. Its stored settings and secrets stay.
 */
export default function ResetKey(props: Props) {
  const [open, setOpen] = useState(false)
  return (
    <>
      <Button
        size="sm"
        variant="ghost"
        icon={<KeyRound size={14} aria-hidden="true" />}
        disabled={!props.online}
        title={props.online ? undefined : 'The node must be online to reset its key'}
        onClick={() => setOpen(true)}
      >
        Reset encryption key
      </Button>
      {open && <Confirm {...props} onClose={() => setOpen(false)} />}
    </>
  )
}

function Confirm({ nodeId, name, onClose }: Props & { onClose: () => void }) {
  const qc = useQueryClient()
  const [typed, setTyped] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const matches = typed.trim().toLowerCase() === name.trim().toLowerCase()
  async function reset(e: FormEvent) {
    e.preventDefault()
    if (!matches) return
    setBusy(true)
    setError('')
    try {
      await resetNodeKey(nodeId, typed.trim())
      toast.success(`Reset the encryption key for ${name}`)
      void qc.invalidateQueries({ queryKey: ['node-liveness'] })
      onClose()
    } catch (err) {
      setError(errorMessage(err, "Couldn't reset the key"))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog open onClose={onClose} dismissible={!busy} title={`Reset the encryption key for ${name}?`}>
      <form onSubmit={reset} className="space-y-4 text-body">
        <p>Phones use this key to read and change the node’s settings and secrets.</p>
        <ul className="list-disc space-y-1 pl-5">
          <li>Every phone that has the current key loses access to this node’s settings until it is set up again.</li>
          <li>The next phone to open the node sets a new key.</li>
          <li>The settings and secrets stored on the node are kept.</li>
        </ul>
        {error && (
          <p role="alert" className="text-small text-danger">
            {error}
          </p>
        )}
        <Input
          label={
            <>
              Type <span className="font-semibold">{name}</span> to confirm
            </>
          }
          value={typed}
          onChange={(e) => setTyped(e.target.value)}
          autoComplete="off"
          spellCheck={false}
          disabled={busy}
          data-autofocus
        />
        <div className="flex flex-wrap gap-2">
          <Button type="submit" variant="danger" loading={busy} disabled={!matches}>
            Reset key
          </Button>
          <Button type="button" variant="ghost" disabled={busy} onClick={onClose}>
            Cancel
          </Button>
        </div>
      </form>
    </Dialog>
  )
}
