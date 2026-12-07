import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import { getPorch, putPorch, type PorchConfig } from '@/api/cameras'
import { facesKey, getFaces } from '@/api/faces'
import { Card, CardHeader, ErrorState, SkeletonList, Switch } from '@/components/ui'
import { errorMessage } from '@/lib/errors'

/**
 * CameraWatchCard is what Jarvis does with one camera's video: the porch feed
 * (docs/cc/porch-feed.md: people, vehicles and animals, on the camera's events), "Recognise
 * faces" (docs/cc/faces.md), which needs the porch feed and the household's facial recognition,
 * and "Keep the stream ready" (docs/decisions/2026-12-07-camera-stream-ready.md). Household admins
 * change them; members see them read-only. The camera's areas are sent back as read; they are
 * drawn on the Areas page (CameraAreasPage).
 */
export default function CameraWatchCard({ hh, device, canEdit }: { hh: string; device: string; canEdit: boolean }) {
  const qc = useQueryClient()
  const key = ['porch', hh, device]
  const porch = useQuery({ queryKey: key, queryFn: () => getPorch(hh, device), retry: false })
  const faces = useQuery({ queryKey: facesKey(hh), queryFn: () => getFaces(hh), retry: false })
  const [saving, setSaving] = useState(false)
  const busy = saving || !canEdit

  async function save(cfg: PorchConfig, change: Partial<PorchConfig>, done: string) {
    setSaving(true)
    try {
      qc.setQueryData(key, await putPorch(hh, device, { ...cfg, ...change }))
      toast.success(done)
    } catch (err) {
      toast.error(errorMessage(err, "Couldn't save the camera"))
    } finally {
      setSaving(false)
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
            label="Keep the stream ready"
            description="Alerts and greetings start a few seconds sooner. In exchange, the camera's video crosses your network all the time (a few Mbit/s, which matters on Wi-Fi). Nothing is recorded."
            checked={porch.data.ready ?? false}
            disabled={busy}
            onCheckedChange={(on) => void save(porch.data, { ready: on }, on ? 'Keeping the stream ready' : 'No longer keeping the stream ready')}
          />
          {!canEdit && <p className="text-small text-text-muted">Only household admins can change these.</p>}
        </>
      )}
    </Card>
  )
}
