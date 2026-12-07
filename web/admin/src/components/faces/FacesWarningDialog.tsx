import { useState } from 'react'
import { Button, Dialog, Input } from '@/components/ui'

/**
 * FacesWarningDialog is the warning an admin accepts before facial recognition first turns on
 * (docs/cc/faces.md D4): visitors' faces are stored without their agreement, some places restrict
 * that, and the household answers for its own local law. The region and the acceptance are
 * recorded on the server. Not legal advice.
 */
export default function FacesWarningDialog({
  open,
  busy,
  onClose,
  onAccept,
}: {
  open: boolean
  busy: boolean
  onClose: () => void
  onAccept: (region: string) => void
}) {
  const [region, setRegion] = useState('')
  const [agreed, setAgreed] = useState(false)
  const ready = agreed && region.trim() !== ''
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title="Before you turn on facial recognition"
      footer={
        <>
          <Button variant="ghost" onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button variant="primary" loading={busy} disabled={!ready} onClick={() => onAccept(region.trim())}>
            Turn on
          </Button>
        </>
      }
    >
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          if (ready) onAccept(region.trim())
        }}
      >
        <div className="space-y-2 text-small text-text">
          <p>
            Jarvis will store the faces of people who come to your cameras, including visitors who haven’t agreed to it. Faces stay on your Jarvis
            server and are never sent anywhere else.
          </p>
          <p>
            Some places restrict this or require consent first, for example Illinois (BIPA), the EU and the UK. Your household is responsible for
            checking the law where you live. This isn’t legal advice.
          </p>
          <p className="text-text-muted">
            You can recognise members and guests only, without keeping strangers’ faces: turn off People you may know.
          </p>
        </div>
        <Input
          label="Where is your household?"
          hint="State or country. It’s recorded with your acceptance."
          value={region}
          onChange={(e) => setRegion(e.target.value)}
          maxLength={100}
          autoComplete="off"
        />
        <label className="flex items-start gap-3 text-small text-text">
          <input type="checkbox" className="mt-1 size-4 accent-[var(--color-primary)]" checked={agreed} onChange={(e) => setAgreed(e.target.checked)} />
          <span>I’ve read this and accept it for my household.</span>
        </label>
      </form>
    </Dialog>
  )
}
