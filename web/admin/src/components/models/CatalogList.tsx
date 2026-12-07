import { useMemo, useState } from 'react'
import { BookOpen, CheckCircle2, Sparkles, Star } from 'lucide-react'
import {
  ALL_LABELS,
  LABEL_TITLE,
  isActiveInstall,
  labelsForKind,
  type CatalogEntry,
  type CatalogResponse,
  type InstallRequest,
  type Label,
} from '@/api/llm'
import { useCatalog, useInstalls, useLabels } from '@/hooks/useModelManager'
import { errorMessage } from '@/lib/errors'
import { formatBytes } from '@/lib/format'
import AssignPicker from './AssignPicker'
import FitBadge, { ResidentsNote } from './FitBadge'
import { currentModels, defaultAssign, fitSummary, recommendedFor, recommendedInstalls } from './logic'
import { useInstallAction } from './useInstallAction'
import { Badge, Button, ErrorState, SkeletonList } from '@/components/ui'
import ModelCard from './ModelCard'

const KIND_GROUPS: { kind: string; title: string }[] = [
  { kind: 'llm', title: 'Language models' },
  { kind: 'embedding', title: 'Embeddings' },
  { kind: 'stt', title: 'Speech to text' },
  { kind: 'tts', title: 'Text to speech' },
  { kind: 'speaker', title: 'Speaker ID' },
  { kind: 'detector', title: 'Camera detection' },
  { kind: 'face_detector', title: 'Face finding' },
  { kind: 'face_embedder', title: 'Face recognition' },
]

function CatalogRow({
  entry,
  recommended,
  current,
  installing,
  onNeedsToken,
}: {
  entry: CatalogEntry
  recommended: CatalogResponse['recommended']
  current: Partial<Record<Label, string>>
  installing: boolean
  onNeedsToken?: (reason: string) => void
}) {
  const [open, setOpen] = useState(false)
  const [assign, setAssign] = useState<Label[]>([])
  const [withMMProj, setWithMMProj] = useState(true)
  const { install, isPending } = useInstallAction(onNeedsToken)
  const recFor = recommendedFor(entry, recommended)
  const usedBy = ALL_LABELS.filter((l) => current[l] === entry.id)

  function toggle() {
    if (!open) {
      setAssign(defaultAssign(entry, recommended, current))
      setWithMMProj(true)
    }
    setOpen(!open)
  }

  function start() {
    const req: InstallRequest = { catalog_id: entry.id, assign }
    if (entry.mmproj) req.with_mmproj = withMMProj
    void install(req, entry.display, () => setOpen(false))
  }

  return (
    <li className="py-3 first:pt-0 last:pb-0" data-testid={`catalog-${entry.id}`}>
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="min-w-0 space-y-1">
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-subheading text-text">{entry.display}</span>
            {recFor.length > 0 && (
              <Badge tone="primary" title={`Recommended for ${recFor.map((l) => LABEL_TITLE[l]).join(', ')}`}>
                <Star size={12} aria-hidden /> Recommended
              </Badge>
            )}
            <FitBadge fit={entry.fit} />
            {entry.mmproj && <Badge>vision</Badge>}
            {entry.thinking && <Badge>thinking</Badge>}
            {entry.directory && <Badge title="A Hugging Face model folder run by mlx-lm, text-only">MLX</Badge>}
          </div>
          <p className="text-small text-text-muted">
            {formatBytes(entry.size)}
            {entry.context_default ? ` · ${entry.context_default.toLocaleString()} context` : ''}
            {entry.prompt_provider ? ` · prompt ${entry.prompt_provider}` : ''} · {fitSummary(entry.fit)}
          </p>
          {entry.notes && <p className="text-small text-text-muted">{entry.notes}</p>}
          {entry.unavailable && <p className="text-small text-warning">{entry.unavailable}</p>}
        </div>
        <div className="flex shrink-0 items-center gap-2">
          {entry.installed ? (
            <Badge tone="success">
              <CheckCircle2 size={12} aria-hidden /> Installed{usedBy.length > 0 ? ` · ${usedBy.join(', ')}` : ''}
            </Badge>
          ) : installing ? (
            <Badge tone="warning">Installing…</Badge>
          ) : entry.unavailable ? null : (
            <Button size="sm" onClick={toggle} aria-expanded={open}>
              {open ? 'Close' : 'Install'}
            </Button>
          )}
        </div>
      </div>

      {open && !entry.installed && (
        <div className="mt-3 space-y-3 rounded-control bg-surface-alt p-3">
          <AssignPicker kind={entry.kind} value={assign} onChange={setAssign} idPrefix={entry.id} />
          {entry.mmproj && (
            <label className="flex items-center gap-2 text-small text-text">
              <input type="checkbox" checked={withMMProj} onChange={(e) => setWithMMProj(e.target.checked)} />
              Include the vision projector (lets this model see images)
            </label>
          )}
          <div className="flex justify-end">
            <Button variant="primary" size="sm" loading={isPending} onClick={start}>
              {`Install ${entry.display}`}
            </Button>
          </div>
        </div>
      )}
    </li>
  )
}

/**
 * CatalogList is the curated catalog with a fit verdict per model, judged next to what already
 * runs on the card. `kinds` narrows it (the A7 wizard shows one kind per sub-step if it wants).
 */
export default function CatalogList({
  kinds,
  onNeedsToken,
  showInstallRecommended = true,
}: {
  kinds?: string[]
  onNeedsToken?: (reason: string) => void
  showInstallRecommended?: boolean
}) {
  const { data, isLoading, isError, error, refetch } = useCatalog()
  const { data: labels } = useLabels()
  const { data: installs } = useInstalls()
  const { installAll, isPending } = useInstallAction(onNeedsToken)

  const current = useMemo(() => currentModels(labels), [labels])
  const installingIds = useMemo(
    () => new Set((installs ?? []).filter(isActiveInstall).map((i) => i.model_id)),
    [installs],
  )

  if (isLoading) {
    return (
      <ModelCard title="Catalog" icon={BookOpen}>
        <SkeletonList rows={4} label="Loading the catalog" />
      </ModelCard>
    )
  }
  if (isError || !data) {
    return (
      <ModelCard title="Catalog" icon={BookOpen}>
        <ErrorState
          className="py-6"
          title="Couldn't load the catalog"
          message={errorMessage(error, 'The server did not answer.')}
          onRetry={() => refetch()}
        />
      </ModelCard>
    )
  }

  const pending = recommendedInstalls(data).filter(
    (r) =>
      !installingIds.has(r.catalog_id ?? '') &&
      // Narrowed to some kinds (a job's "Set up"), it installs only those kinds' recommendations.
      (!kinds || kinds.includes(data.models.find((m) => m.id === r.catalog_id)?.kind ?? '')),
  )
  const groups = KIND_GROUPS.filter((g) => !kinds || kinds.includes(g.kind))

  function installRecommended() {
    void installAll(
      pending.map((req) => ({
        req,
        name: data!.models.find((m) => m.id === req.catalog_id)?.display ?? req.catalog_id ?? 'model',
      })),
    )
  }

  return (
    <ModelCard
      title="Catalog"
      icon={BookOpen}
      description="Tested models with pinned downloads. The verdict accounts for what already runs on your GPU."
      actions={
        showInstallRecommended && pending.length > 0 ? (
          <Button
            variant="primary"
            size="sm"
            icon={<Sparkles size={14} aria-hidden />}
            loading={isPending}
            onClick={installRecommended}
            title={pending.map((r) => `${r.catalog_id} → ${(r.assign ?? []).join(', ')}`).join('\n')}
          >
            Install recommended ({pending.length})
          </Button>
        ) : undefined
      }
    >
      <div className="space-y-6">
        <ResidentsNote residents={data.residents} />
        {groups.map((g) => {
          const entries = data.models.filter((m) => m.kind === g.kind)
          if (entries.length === 0) return null
          return (
            <div key={g.kind} className="space-y-3">
              <h3 className="border-b border-border pb-2 text-subheading text-text">
                {g.title}
                {labelsForKind(g.kind).length > 0 && (
                  <span className="ml-2 text-small font-normal text-text-muted">
                    ({labelsForKind(g.kind).map((l) => LABEL_TITLE[l]).join(', ')})
                  </span>
                )}
              </h3>
              <ul className="divide-y divide-border">
                {entries.map((e) => (
                  <CatalogRow
                    key={e.id}
                    entry={e}
                    recommended={data.recommended}
                    current={current}
                    installing={installingIds.has(e.id)}
                    onNeedsToken={onNeedsToken}
                  />
                ))}
              </ul>
            </div>
          )
        })}
      </div>
    </ModelCard>
  )
}
