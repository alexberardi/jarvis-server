import { useEffect, useState } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import { Trash2 } from 'lucide-react'
import { pollUninstall, requestUninstall } from '@/api/addonSetup'
import { Alert, Button, Dialog } from '@/components/ui'
import { errorMessage } from '@/lib/errors'

interface UninstallAddonProps {
  nodeId: string
  nodeName: string
  pkg: string
  title: string
  /** The shared sign-ins it uses ("Google"): those stay. */
  signIns: string[]
  online: boolean
  onDone: () => void
}

/** UninstallAddon removes the add-on from this device with everything it kept there. */
export default function UninstallAddon({ nodeId, nodeName, pkg, title, signIns, online, onDone }: UninstallAddonProps) {
  const [open, setOpen] = useState(false)
  const start = useMutation({ mutationFn: () => requestUninstall(nodeId, pkg) })
  const poll = useQuery({
    queryKey: ['uninstall', nodeId, start.data],
    queryFn: () => pollUninstall(nodeId, start.data!),
    enabled: !!start.data,
    refetchInterval: (q) => (q.state.data && q.state.data.status !== 'pending' && q.state.data.status !== 'restarting' ? false : 1500),
  })
  const status = poll.data?.status
  const failed = start.isError || poll.isError || status === 'failed' || status === 'expired'
  const busy = start.isPending || (start.isSuccess && !failed)

  useEffect(() => {
    if (status === 'completed') onDone()
    // onDone leaves the page; only the status decides when.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [status])

  return (
    <section aria-labelledby="uninstall-addon" className="flex flex-wrap items-center justify-between gap-3 border-t border-border pt-4">
      <div className="min-w-0 flex-1 basis-60">
        <h2 id="uninstall-addon" className="text-subheading text-text">
          Uninstall
        </h2>
        <p className="text-small text-text-muted">
          {online ? `Removes ${title} from ${nodeName}, with its settings, passwords and keys.` : `${nodeName} has to be online to uninstall ${title}.`}
        </p>
      </div>
      <Button size="sm" variant="danger" disabled={!online} icon={<Trash2 size={14} aria-hidden />} onClick={() => setOpen(true)}>
        Uninstall
      </Button>
      <Dialog
        open={open}
        onClose={() => {
          if (busy) return
          setOpen(false)
          start.reset()
        }}
        dismissible={!busy}
        title={`Uninstall ${title}?`}
        description={`This deletes its settings, passwords, keys and saved data on ${nodeName}, for everyone who uses it there.`}
        footer={
          <>
            <Button
              disabled={busy}
              onClick={() => {
                setOpen(false)
                start.reset()
              }}
            >
              Keep it
            </Button>
            <Button variant="danger" loading={busy} onClick={() => start.mutate()}>
              {failed ? 'Try again' : 'Uninstall'}
            </Button>
          </>
        }
      >
        {signIns.length > 0 && (
          <p className="text-body text-text">
            Your {signIns.join(' and ')} sign-in{signIns.length > 1 ? 's stay' : ' stays'}; other add-ons use {signIns.length > 1 ? 'them' : 'it'}.
          </p>
        )}
        {failed && (
          <Alert tone="danger" className="mt-3" title={`${title} wasn’t uninstalled`}>
            {start.isError
              ? errorMessage(start.error, 'Could not start it. Try again.')
              : poll.isError
                ? errorMessage(poll.error, 'Could not check on it. Try again.')
                : (poll.data?.error_message ?? `${nodeName} didn’t answer. Check that it is on, then try again.`)}
          </Alert>
        )}
      </Dialog>
    </section>
  )
}
