import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import { getPorch, putPorch, type PorchConfig } from '@/api/cameras'
import { facesKey, getFaces } from '@/api/faces'
import { Card, CardHeader, ErrorState, SkeletonList, Switch } from '@/components/ui'
import { errorMessage } from '@/lib/errors'

/**
 * CameraWatchCard is what Jarvis does with one camera's video (household admins): the porch feed
 * (docs/cc/porch-feed.md: people, vehicles and animals, on the camera's events) and "Recognise
 * faces" (docs/cc/faces.md), which needs the porch feed and the household's facial recognition,
 * and "Watch continuously" (docs/cc/porch-watch.md), the sub stream watched all day.
 * The camera's areas are sent back as read; they are drawn on the Areas page (CameraAreasPage).
 */
export default function CameraWatchCard({ hh, device }: { hh: string; device: string }) {
  const qc = useQueryClient()
  const key = ['porch', hh, device]
  const porch = useQuery({ queryKey: key, queryFn: () => getPorch(hh, device), retry: false })
  const faces = useQuery({ queryKey: facesKey(hh), queryFn: () => getFaces(hh), retry: false })
  const [busy, setBusy] = useState(false)

  async function save(cfg: PorchConfig, change: Partial<PorchConfig>, done: string) {
    setBusy(true)
    try {
      qc.setQueryData(key, await putPorch(hh, device, { ...cfg, ...change }))
      toast.success(done)
    } catch (err) {
      toast.error(errorMessage(err, "Couldn't save the camera"))
    } finally {
      setBusy(false)
    }
  }

  const householdFaces = faces.data?.enabled ?? false
  return (
    <Card as="section" aria-labelledby="camera-watch" className="space-y-4">
      <CardHeader id="camera-watch" title="What Jarvis watches for" description="Video is looked at on your Jarvis server and never sent anywhere else." />
      {porch.isPending ? (
        <SkeletonList rows={2} />
      ) : porch.isError ? (
        <ErrorState title="Couldn't load the camera's settings" message={errorMessage(porch.error, 'Try again.')} onRetry={() => porch.refetch()} />
      ) : (
        <>
          <Switch
            label="People and vehicles"
            description="When the camera sees movement, Jarvis keeps track of who and what came by."
            checked={porch.data.enabled}
            disabled={busy}
            onCheckedChange={(on) => void save(porch.data, { enabled: on }, on ? 'Watching this camera' : 'Stopped watching this camera')}
          />
          <Switch
            label="Recognise faces"
            description={
              !householdFaces ? (
                <>
                  Turn on facial recognition for the household first, on the <Link to="/household" className="underline">Household page</Link>.
                </>
              ) : !porch.data.enabled ? (
                'Needs People and vehicles on.'
              ) : (
                'Names members and guests who come to this camera.'
              )
            }
            checked={porch.data.faces ?? false}
            disabled={busy || ((!householdFaces || !porch.data.enabled) && !porch.data.faces)}
            onCheckedChange={(on) => void save(porch.data, { faces: on }, on ? 'Recognising faces on this camera' : 'Not recognising faces on this camera')}
          />
          <Switch
            label="Watch continuously"
            description={
              !porch.data.enabled
                ? 'Needs People and vehicles on.'
                : "Jarvis watches the camera's low-resolution video all the time, so it can greet people as they walk up instead of after the camera's own alert. That video crosses your home network all day; nothing is recorded."
            }
            checked={porch.data.watch ?? false}
            disabled={busy || (!porch.data.enabled && !porch.data.watch)}
            onCheckedChange={(on) => void save(porch.data, { watch: on }, on ? 'Watching this camera continuously' : 'Watching this camera only on its alerts')}
          />
        </>
      )}
    </Card>
  )
}
