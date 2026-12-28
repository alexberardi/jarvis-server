import { useEffect, useRef, useState } from 'react'
import { Link, useLocation, useParams } from 'react-router-dom'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowLeft, ImageOff, Plus, Trash2, VideoOff } from 'lucide-react'
import { getPorch, listCameras, putPorch } from '@/api/cameras'
import { Alert, Button, Card, CardHeader, EmptyState, ErrorState, PageHeader, Select, Skeleton, SkeletonList, Switch, buttonStyles, toast } from '@/components/ui'
import { useAuth } from '@/hooks/useAuth'
import { KINDS, MAX_AREAS, MAX_POINTS, MIN_POINTS, kindLabel, needsApproach, newID, toPicture, clampPoint, validateAreas, type Area, type Point } from '@/lib/areas'
import { errorMessage } from '@/lib/errors'
import { cn } from '@/lib/utils'

/**
 * CameraAreasPage is the area editor (docs/cc/porch-feed.md assumption 3): household admins draw
 * a camera's areas on a frozen frame from the live view (router state `frame`, a data URL) or a
 * blank 4:3 picture, and save them all at once; members see them read-only.
 */
export default function CameraAreasPage() {
  const { id = '' } = useParams()
  const frame = (useLocation().state as { frame?: string } | null)?.frame
  const { activeHouseholdId: hh, households } = useAuth()
  const role = households.find((h) => h.id === hh)?.role
  const isAdmin = role === 'admin' || role === 'owner'
  const cameras = useQuery({ queryKey: ['cameras', hh], queryFn: ({ signal }) => listCameras(hh!, signal), enabled: !!hh, retry: false })
  const porch = useQuery({ queryKey: ['porch', hh, id], queryFn: () => getPorch(hh!, id), enabled: !!hh, retry: false })
  const camera = cameras.data?.find((c) => c.device_id === id)

  return (
    <div className="mx-auto max-w-4xl space-y-4">
      <Link to={`/devices/${encodeURIComponent(id)}/live`} className="inline-flex min-h-10 items-center gap-1 rounded-control text-small text-text-muted transition-colors duration-(--duration-hover) hover:text-text">
        <ArrowLeft size={16} aria-hidden /> Live view
      </Link>
      {!hh ? <EmptyState title="Select a household" description="Choose a household to see its cameras." />
        : cameras.isError || porch.isError ? <Card flush><ErrorState title="Couldn't load the camera's areas" message={errorMessage(cameras.error ?? porch.error)} onRetry={() => { void cameras.refetch(); void porch.refetch() }} /></Card>
        : cameras.isPending || porch.isPending ? <><Skeleton className="aspect-[4/3] h-auto w-full rounded-card" /><SkeletonList rows={2} /></>
        : !camera ? <Card flush><EmptyState icon={<VideoOff size={20} />} title="Camera not found" description="It may have been removed from this household."
            action={<Link to="/cameras" className={buttonStyles({})}>Back to cameras</Link>} /></Card>
        : <>
          <PageHeader title="Detection zones" description={`${camera.name}: the parts of the picture Jarvis watches.`} />
          <Editor key={`${hh}:${id}`} hh={hh} device={id} enabled={porch.data.enabled} saved={porch.data.areas} frame={frame} editable={isAdmin} />
        </>}
    </div>
  )
}

type Sel = { area: number; point: number | null } | null

function Editor({ hh, device, enabled, saved, frame, editable }: { hh: string; device: string; enabled: boolean; saved: Area[]; frame?: string; editable: boolean }) {
  const qc = useQueryClient()
  const [areas, setAreas] = useState<Area[]>(saved)
  const [sel, setSel] = useState<Sel>(null)
  const [drawing, setDrawing] = useState(false) // the selected area is being placed, point by point
  const [kind, setKind] = useState('porch')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const dirty = JSON.stringify(areas) !== JSON.stringify(saved)
  const current = sel ? areas[sel.area] : undefined

  const change = (i: number, f: (a: Area) => Area) => { setError(''); setAreas((as) => as.map((a, j) => (j === i ? f(a) : a))) }
  const setPoint = (i: number, p: number, pt: Point) => change(i, (a) => ({ ...a, points: a.points.map((q, k) => (k === p ? pt : q)) }))
  const canRemovePoint = !!current && sel?.point != null && (drawing || current.points.length > MIN_POINTS)

  function addPoint(pt: Point) {
    if (!sel || !current || current.points.length >= MAX_POINTS) return
    change(sel.area, (a) => ({ ...a, points: [...a.points, pt] }))
    setSel({ area: sel.area, point: current.points.length })
  }
  function removePoint() {
    if (!sel || sel.point == null || !canRemovePoint) return
    const p = sel.point
    change(sel.area, (a) => ({ ...a, points: a.points.filter((_, k) => k !== p) }))
    setSel({ area: sel.area, point: null })
  }
  function startArea() {
    setError('')
    setAreas((as) => [...as, { id: newID(kind, as), kind, points: [] }])
    setSel({ area: areas.length, point: null })
    setDrawing(true)
  }
  function deleteArea(i: number) {
    setError('')
    setAreas((as) => as.filter((_, j) => j !== i))
    setSel(null)
    setDrawing(false)
  }
  function cancelDrawing() {
    if (sel) deleteArea(sel.area)
  }

  async function save() {
    const invalid = validateAreas(areas)
    if (invalid) return setError(invalid)
    setBusy(true)
    try {
      // faces is left out, so the server keeps it as it is.
      const stored = await putPorch(hh, device, { enabled, areas })
      qc.setQueryData(['porch', hh, device], stored)
      setAreas(stored.areas)
      setSel(null)
      toast.success('Areas saved')
    } catch (err) {
      setError(errorMessage(err, "Couldn't save the areas"))
    } finally {
      setBusy(false)
    }
  }

  return <>
    <Card flush className="overflow-hidden">
      <Picture areas={areas} sel={sel} drawing={drawing} editable={editable} frame={frame}
        onSelect={(i) => !drawing && setSel(i == null ? null : { area: i, point: null })}
        onSelectPoint={(p) => sel && setSel({ area: sel.area, point: p })}
        onAddPoint={addPoint} onMovePoint={(p, pt) => sel && setPoint(sel.area, p, pt)} onRemovePoint={removePoint} />
      {editable && <div className="flex flex-wrap items-end gap-3 border-t border-border p-3">
        {drawing && current ? <>
          <p role="status" className="min-w-0 flex-1 basis-56 text-small text-text-muted">
            {current.points.length >= MAX_POINTS ? `An area can have at most ${MAX_POINTS} points.`
              : current.points.length < MIN_POINTS ? `Tap or click the picture to place the ${kindLabel(current.kind)} area's corners (${current.points.length} of at least ${MIN_POINTS}).`
              : `${current.points.length} points. Keep adding corners, or finish the area.`}
          </p>
          <div className="grid w-full grid-cols-2 gap-2 sm:flex sm:w-auto">
            {sel?.point != null && <Button onClick={removePoint} className="max-sm:col-span-2" icon={<Trash2 size={16} aria-hidden />}>Remove point</Button>}
            <Button variant="ghost" onClick={cancelDrawing}>Cancel</Button>
            <Button variant="primary" disabled={current.points.length < MIN_POINTS} onClick={() => { setDrawing(false); setSel({ area: sel!.area, point: null }) }}>Finish area</Button>
          </div>
        </> : <>
          <Select label="New area" options={KINDS} value={kind} onValueChange={setKind} wrapperClassName="w-40" disabled={areas.length >= MAX_AREAS} />
          <Button onClick={startArea} disabled={areas.length >= MAX_AREAS} icon={<Plus size={16} aria-hidden />}>Add area</Button>
          {sel?.point != null && <Button onClick={removePoint} disabled={!canRemovePoint} icon={<Trash2 size={16} aria-hidden />}
            title={canRemovePoint ? undefined : `An area needs at least ${MIN_POINTS} points`}>Remove point</Button>}
          {areas.length >= MAX_AREAS && <p className="w-full text-small text-text-muted">A camera can have at most {MAX_AREAS} areas.</p>}
        </>}
      </div>}
    </Card>

    <Card as="section" aria-labelledby="areas-list" className="space-y-4">
      <CardHeader id="areas-list" title="This camera's areas"
        description={<>With no areas, everything the camera sees counts. Once there is one, anything outside every area is ignored: draw where people stand and where wheels touch the ground. Record clips keeps a video of anyone who steps into that area, from a few seconds before, for as long as the household keeps camera pictures, and sends a push.</>} />
      {areas.length === 0 ? <p className="text-small text-text-muted">{editable ? 'No areas yet. Pick a kind and add one.' : 'No areas yet. A household admin can draw them.'}</p>
        : <ul className="divide-y divide-border rounded-control border border-border">
          {areas.map((a, i) => (
            <li key={i} className={cn('flex flex-wrap items-center gap-x-3 gap-y-2 px-3 py-2', sel?.area === i && 'bg-primary-soft')}>
              <button type="button" disabled={drawing} aria-pressed={sel?.area === i} onClick={() => setSel(sel?.area === i ? null : { area: i, point: null })}
                className="min-h-10 min-w-0 flex-1 rounded-control text-left disabled:cursor-default">
                <span className="block text-subheading text-text">{kindLabel(a.kind)}</span>
                <span className="block text-small text-text-muted">{a.points.length} {a.points.length === 1 ? 'point' : 'points'}{!editable && a.record ? ' · Records clips' : ''}</span>
              </button>
              {editable && <Switch label="Record clips" aria-label={`Record clips in the ${kindLabel(a.kind)} area`} checked={!!a.record} disabled={drawing}
                onCheckedChange={(on) => change(i, (x) => ({ id: x.id, kind: x.kind, points: x.points, ...(on && { record: true }) }))} />}
              {editable && !(drawing && sel?.area === i) &&
                <Button size="icon" variant="ghost" disabled={drawing} aria-label={`Delete the ${kindLabel(a.kind)} area`} onClick={() => deleteArea(i)} icon={<Trash2 size={16} aria-hidden />} />}
            </li>
          ))}
        </ul>}
      {needsApproach(areas) && <Alert tone="warning" title="No porch or path area">
        People are seen arriving when they walk into a porch or path area. Without one, nobody coming to the door is noticed.
      </Alert>}
      {error && <Alert tone="danger">{error}</Alert>}
      {editable && <div className="flex flex-wrap justify-end gap-2">
        <Button variant="ghost" disabled={!dirty || busy || drawing} onClick={() => { setAreas(saved); setSel(null); setError('') }}>Discard changes</Button>
        <Button variant="primary" disabled={!dirty || drawing} loading={busy} onClick={() => void save()}>Save areas</Button>
      </div>}
    </Card>
  </>
}

interface PictureProps {
  areas: Area[]
  sel: Sel
  drawing: boolean
  editable: boolean
  frame?: string
  onSelect: (i: number | null) => void
  onSelectPoint: (p: number) => void
  onAddPoint: (pt: Point) => void
  onMovePoint: (p: number, pt: Point) => void
  onRemovePoint: () => void
}

/**
 * Picture is the frame with the areas over it: an SVG in the picture's 0..1 coordinates for the
 * outlines, and HTML buttons for the selected area's points (44px touch targets, focusable: the
 * arrow keys move a point, Delete removes it). While drawing, a tap places a point, and Enter on
 * the focused picture places one in the middle for the arrow keys to move.
 */
function Picture({ areas, sel, drawing, editable, frame, onSelect, onSelectPoint, onAddPoint, onMovePoint, onRemovePoint }: PictureProps) {
  const box = useRef<HTMLDivElement>(null)
  const handles = useRef<(HTMLButtonElement | null)[]>([])
  const [aspect, setAspect] = useState(4 / 3)
  const [failed, setFailed] = useState(false)
  const dragging = useRef<number | null>(null)
  const selected = sel ? areas[sel.area] : undefined
  useEffect(() => { if (sel?.point != null) handles.current[sel.point]?.focus() }, [sel?.area, sel?.point])

  const at = (e: { clientX: number; clientY: number }) => toPicture(e.clientX, e.clientY, box.current!.getBoundingClientRect())
  const showFrame = !!frame && !failed

  // At most 65% of the screen's height, so the buttons under the picture stay in view.
  return <div className="bg-background">
    <div ref={box} style={{ aspectRatio: aspect, maxWidth: `calc(65dvh * ${aspect})` }}
      className={cn('relative mx-auto w-full select-none overflow-hidden bg-surface-alt', drawing && 'cursor-crosshair')}
      tabIndex={drawing ? 0 : undefined}
      aria-label={drawing ? 'Camera picture: tap to place a point, or press Enter to place one in the middle' : undefined}
      role={drawing ? 'application' : undefined}
      onClick={(e) => (drawing ? onAddPoint(at(e)) : onSelect(null))}
      onKeyDown={(e) => { if (drawing && e.key === 'Enter' && e.target === e.currentTarget) { e.preventDefault(); onAddPoint([0.5, 0.5]) } }}>
      {showFrame && <img src={frame} alt="A frozen frame from the camera" draggable={false} className="absolute inset-0 size-full"
            onLoad={(e) => { const i = e.currentTarget; if (i.naturalWidth && i.naturalHeight) setAspect(i.naturalWidth / i.naturalHeight) }}
            onError={() => setFailed(true)} />}
      <svg viewBox="0 0 1 1" preserveAspectRatio="none" className="absolute inset-0 size-full" aria-hidden>
        {areas.map((a, i) => {
          const on = sel?.area === i
          const pts = a.points.map((p) => p.join(',')).join(' ')
          const style = { vectorEffect: 'non-scaling-stroke' } as const
          return drawing && on
            ? <polygon key={i} points={pts} fill="var(--color-primary)" fillOpacity={0.15} stroke="var(--color-primary)" strokeWidth={2} strokeDasharray="6 4" style={style} />
            : <polygon key={i} points={pts} fill="var(--color-primary)" fillOpacity={on ? 0.3 : 0.15} stroke="var(--color-primary)" strokeWidth={on ? 3 : 2} style={style}
                className={cn(!drawing && 'cursor-pointer')}
                onClick={(e) => { if (!drawing) { e.stopPropagation(); onSelect(i) } }} />
        })}
      </svg>
      {areas.map((a, i) => a.points.length > 0 && !(drawing && sel?.area === i) && (
        <span key={i} className="pointer-events-none absolute -translate-x-1/2 -translate-y-1/2 rounded-full bg-surface/90 px-2 py-0.5 text-small font-medium text-text"
          style={centre(a.points)}>{kindLabel(a.kind)}</span>
      ))}
      {editable && selected?.points.map((p, k) => (
        <button key={k} ref={(el) => { handles.current[k] = el }} type="button"
          aria-label={`${kindLabel(selected.kind)} area, point ${k + 1} of ${selected.points.length}`} aria-pressed={sel?.point === k}
          className="group absolute flex size-11 -translate-x-1/2 -translate-y-1/2 touch-none items-center justify-center rounded-full outline-none"
          style={{ left: `${p[0] * 100}%`, top: `${p[1] * 100}%` }}
          onClick={(e) => e.stopPropagation()}
          onPointerDown={(e) => { if (e.button) return; e.stopPropagation(); e.currentTarget.setPointerCapture(e.pointerId); dragging.current = k; onSelectPoint(k) }}
          onPointerMove={(e) => { if (dragging.current === k) onMovePoint(k, at(e)) }}
          onPointerUp={() => { dragging.current = null }} onPointerCancel={() => { dragging.current = null }}
          onKeyDown={(e) => {
            const step = e.shiftKey ? 0.05 : 0.01
            const d: Record<string, Point> = { ArrowLeft: [-step, 0], ArrowRight: [step, 0], ArrowUp: [0, -step], ArrowDown: [0, step] }
            if (d[e.key]) { e.preventDefault(); onSelectPoint(k); onMovePoint(k, clampPoint(p[0] + d[e.key][0], p[1] + d[e.key][1])) }
            else if (e.key === 'Delete' || e.key === 'Backspace') { e.preventDefault(); onRemovePoint() }
          }}
          onFocus={() => sel?.point !== k && onSelectPoint(k)}>
          <span className={cn('size-3.5 rounded-full border-2 border-on-primary bg-primary shadow-[0_1px_2px_rgb(0_0_0/0.4)]',
            'group-focus-visible:outline-2 group-focus-visible:outline-offset-2 group-focus-visible:outline-focus',
            sel?.point === k && 'size-5')} />
        </button>
      ))}
    </div>
    {!showFrame && <p className="flex items-start gap-2 border-t border-border px-3 py-2 text-small text-text-muted">
      <ImageOff size={16} aria-hidden className="mt-0.5 shrink-0" />
      No picture from the camera. Open Areas from the live view while it plays to draw on a frozen frame.
    </p>}
  </div>
}

/** centre is where an area's label goes: the average of its points. */
function centre(points: Point[]): { left: string; top: string } {
  const n = points.length
  return { left: `${(points.reduce((s, p) => s + p[0], 0) / n) * 100}%`, top: `${(points.reduce((s, p) => s + p[1], 0) / n) * 100}%` }
}
