import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { BrainCircuit, ChevronDown, Filter, ListChecks, X } from 'lucide-react'
import { toast } from 'sonner'
import { getVoices, sampleVoice } from '@/api/tts'
import BrainPicker from '@/components/brain/BrainPicker'
import { brainOf } from '@/components/brain/brain'
import CatalogList from '@/components/models/CatalogList'
import FeatureModelsCard from '@/components/models/FeatureModelsCard'
import HardwarePanel from '@/components/models/HardwarePanel'
import HfBrowser from '@/components/models/HfBrowser'
import HfTokenPrompt from '@/components/models/HfTokenPrompt'
import InstalledList from '@/components/models/InstalledList'
import InstallsList from '@/components/models/InstallsList'
import LabelsEditor from '@/components/models/LabelsEditor'
import ModelCard from '@/components/models/ModelCard'
import PromptEditorCard from '@/components/models/PromptEditorCard'
import PromptProviderCard from '@/components/models/PromptProviderCard'
import SpeechCard from '@/components/models/SpeechCard'
import { ScreenSettings } from '@/components/settings/ScreenAdvanced'
import { Banner, Button, Card, PageHeader, Switch, buttonStyles } from '@/components/ui'
import JobChecklist from '@/components/setup/JobChecklist'
import { isModelJob, jobDef, jobFailure, jobFor, jobStateText, underWay, voiceInfo, type JobId } from '@/components/setup/jobs'
import { useCameraInstalls } from '@/components/setup/useCameraInstalls'
import { useLabels, usePutLabels } from '@/hooks/useModelManager'
import { useAllSettings, useUpdateSetting } from '@/hooks/useSettings'
import { useSetupState } from '@/hooks/useSetup'
import { errorMessage } from '@/lib/errors'
import { cn } from '@/lib/utils'

/** The Advanced groups (S5); ids are also the old Models page's ?tab= values, so its links still land. */
const GROUPS = [
  { id: 'jobs', name: 'Models for each job', line: 'Which model each feature uses, the speech services, and what each job has.' },
  { id: 'catalog', name: 'Model library', line: 'Tested models to download, plus any from Hugging Face.' },
  { id: 'installed', name: 'Downloaded models', line: 'What is on this computer and how much space it uses.' },
  { id: 'hardware', name: 'Hardware', line: 'Graphics cards, and which model runs on which.' },
  { id: 'engine', name: 'Engine settings', line: 'What each part runs on: a different model for working on its own, context size, GPU layers, extra flags.' },
  { id: 'prompts', name: 'Prompts', line: 'The instructions Jarvis is given, and how tools are called.' },
  { id: 'settings', name: 'Every setting', line: 'Speech, pictures, downloads and the rest, one setting at a time.' },
] as const
/** The settings screens this page holds; Settings search opens them with ?advanced= (S8). */
const SCREENS = ['brain', 'brain.models']
type Group = (typeof GROUPS)[number]['id']

interface Row {
  name: string
  status: string
  /** The status reads as a problem or as off (warning colour). */
  off?: boolean
  /** The status is a failure (danger colour), e.g. a download that failed. */
  failed?: boolean
  actions?: ReactNode
}

/** usesName reads a card inside a sentence ("Uses your other computer"). */
function usesName(c: { id: string; name: string }): string {
  return c.id === 'local' ? 'this computer' : c.id === 'other' ? 'your other computer' : c.name
}

function settingOn(data: ReturnType<typeof useAllSettings>['data'], service: string, key: string): boolean | undefined {
  const row = data?.services.find((s) => s.service_name === service)?.settings.find((s) => s.key === key)
  return row ? row.value === true || row.value === 'true' : undefined
}

/**
 * BrainPage is Jarvis's brain (docs/SIMPLE-SETUP.md S5), which replaces the Models page: the
 * brain card with Change (the five cards), What Jarvis can do (a status line and a switch or a
 * button per feature), and a folded Advanced holding every Models control, regrouped. The old
 * `?tab=` and `?job=` links open Advanced on their group.
 */
export default function BrainPage() {
  const [params, setParams] = useSearchParams()
  const [tokenReason, setTokenReason] = useState<string | null>(null)
  const [changing, setChanging] = useState(false)
  const advanced = params.get('advanced') ?? ''
  const asked = params.get('tab') ?? (SCREENS.includes(advanced) ? 'settings' : null)
  const askedJob = jobDef(params.get('job') ?? '')
  const filter = isModelJob(askedJob) ? askedJob : undefined
  const [open, setOpen] = useState(!!(asked || filter))
  const group: Group = GROUPS.find((g) => g.id === asked)?.id ?? (filter ? 'catalog' : 'jobs')
  const advancedRef = useRef<HTMLDivElement>(null)

  const setup = useSetupState()
  const labels = useLabels()
  const settings = useAllSettings()
  const voices = useQuery({ queryKey: ['tts', 'voices'], queryFn: getVoices, staleTime: 60_000 })
  const put = usePutLabels()
  const update = useUpdateSetting()
  const { installFFmpeg, installDetector, isPending: cameraInstalling } = useCameraInstalls()

  useEffect(() => {
    if (asked || filter) advancedRef.current?.scrollIntoView?.({ behavior: 'smooth', block: 'start' })
  }, [asked, filter])

  function setQuery(patch: Record<string, string | null>) {
    const next = new URLSearchParams(params)
    for (const [k, v] of Object.entries(patch)) {
      if (v) next.set(k, v)
      else next.delete(k)
    }
    setParams(next, { replace: true })
  }
  const openAdvanced = (tab: Group, job: string | null = null) => {
    setOpen(true)
    setQuery({ tab, job })
  }
  const showJob = (id: string | null) => setQuery({ job: id, tab: 'catalog' })

  const jobs = setup.data?.jobs
  const job = (id: JobId) => jobFor(jobs, id)
  const label = (name: string) => labels.data?.labels.find((l) => l.label === name)
  const live = label('live')
  const brain = brainOf(live?.config)
  const llmJob = job('llm')
  // A remote live label with a reason is a cloud brain refusing requests (N7).
  const problem =
    live && (['failed', 'degraded'].includes(live.state) || live.config.problem || (live.state === 'remote' && live.reason))
      ? live.reason || live.config.problem
      : undefined

  let brainStatus: string
  if (!brain) brainStatus = "Jarvis can't answer until it has a brain."
  else if (llmJob.state === 'downloading' || llmJob.state === 'loading') brainStatus = jobStateText(llmJob)
  else if (problem) brainStatus = problem
  else if (brain.id === 'local') brainStatus = 'Running on this computer'
  else if (brain.id === 'other') brainStatus = 'Connected to your other computer'
  else brainStatus = 'Key saved'

  const setUp = (id: JobId, title: string) =>
    job(id).state === 'failed' ? (
      <Button size="sm" onClick={() => openAdvanced('catalog', id)} aria-label={`Try again: ${title}`}>
        Try again
      </Button>
    ) : (
      <Button size="sm" onClick={() => openAdvanced('catalog', id)} aria-label={`Set up ${title}`}>
        Set up
      </Button>
    )
  const toggle = (name: string, on: boolean, flip: (on: boolean) => void) => (
    <Switch aria-label={name} checked={on} onCheckedChange={flip} disabled={put.isPending || update.isPending} />
  )
  const write = (service: string, key: string, value: boolean) =>
    update.mutate({ serviceName: service, key, value }, { onError: (err) => toast.error(`Couldn't save: ${errorMessage(err)}`) })

  async function hear() {
    const v = voices.data?.current
    if (!v) return
    try {
      const { blob } = await sampleVoice(v)
      await new Audio(URL.createObjectURL(blob)).play()
    } catch (err) {
      toast.error(`Couldn't play the voice: ${errorMessage(err)}`)
    }
  }

  // What Jarvis can do: a switch where a setting turns the feature on or off, a button otherwise.
  const rows: Row[] = []
  rows.push({
    name: 'Talking and answering',
    status: brain ? (underWay(llmJob.state) || live?.state === 'remote' ? `Uses ${usesName(brain)}` : jobStateText(llmJob)) : 'Not set up. Choose a brain above.',
    off: !brain,
    actions: brain && (
      <Link to="/chat" className={buttonStyles({ size: 'sm' })}>
        Try it
      </Link>
    ),
  })

  const bg = label('background')
  const bgBrain = brainOf(bg?.config)
  rows.push({
    name: 'Working on its own',
    status:
      bg?.config.engine === 'off' || !bgBrain
        ? 'Off. Reminders, sorting your inbox and errands wait for you to ask.'
        : `Reminders, sorting your inbox, errands and the daily check-in. Uses ${usesName(bgBrain)}${bg?.config.shared_with || bgBrain.id === brain?.id ? ' too' : ''}.`,
    off: bg?.config.engine === 'off' || !bgBrain,
    actions: (
      <Button size="sm" onClick={() => openAdvanced('engine')} aria-label="Change what works on its own">
        Change
      </Button>
    ),
  })

  const stt = label('stt')
  const sttSet = !!(stt?.config.model || stt?.config.remote_url) || underWay(job('stt').state)
  const hearing = sttSet && stt?.config.engine !== 'off'
  const sttFailed = sttSet ? null : jobFailure(job('stt'))
  rows.push({
    name: 'Hearing you',
    status: !sttSet
      ? (sttFailed ?? 'Not set up. Needed to talk to Jarvis out loud.')
      : !hearing
        ? 'Off. Jarvis only reads what you type.'
        : stt?.config.engine === 'remote'
          ? 'Understands speech with an online service'
          : 'Understands speech on this computer',
    off: !hearing,
    failed: !!sttFailed,
    actions: !sttSet
      ? setUp('stt', 'Hearing you')
      : // Back on, a whisper model wins over a remote service (no audio leaves home unasked), even
        // when that model is only the remote's CPU fallback; the user picks remote again in Advanced.
        toggle('Hearing you', hearing, (on) =>
          put.mutate(
            { stt: { engine: on ? (stt?.config.remote_url && !stt.config.model ? 'remote' : 'local') : 'off' } },
            { onError: (err) => toast.error(`Couldn't save: ${errorMessage(err)}`) },
          ),
        ),
  })

  const voiceJob = job('voice')
  const current = voices.data?.current
  rows.push({
    name: 'Speaking voice',
    status: underWay(voiceJob.state)
      ? voiceJob.state === 'ready' && current
        ? `Voice: ${voices.data?.names?.[current] ?? voiceInfo(current).name}`
        : jobStateText(voiceJob)
      : (jobFailure(voiceJob) ?? 'Not set up. Jarvis answers in writing only.'),
    off: !underWay(voiceJob.state),
    failed: voiceJob.state === 'failed',
    actions:
      voiceJob.state === 'ready' && current ? (
        <Button size="sm" onClick={hear}>
          Hear it
        </Button>
      ) : (
        !underWay(voiceJob.state) && setUp('voice', 'Speaking voice')
      ),
  })

  const speakerReady = underWay(job('speaker').state)
  const recognition = settingOn(settings.data, 'stt', 'voice.recognition_enabled') ?? false
  rows.push({
    name: 'Knowing who is talking',
    status: !speakerReady
      ? (jobFailure(job('speaker')) ?? 'Not set up. Needs a small download first.')
      : recognition
        ? 'Knows each person by their voice'
        : 'Off. Each person says a few sentences to a Jarvis speaker or this computer.',
    off: !speakerReady || !recognition,
    failed: job('speaker').state === 'failed',
    actions: speakerReady
      ? toggle('Knowing who is talking', recognition, (on) => write('stt', 'voice.recognition_enabled', on))
      : setUp('speaker', 'Knowing who is talking'),
  })

  const memory = settingOn(settings.data, 'cc', 'memory.enabled') ?? true
  const searchReady = underWay(job('memory').state)
  rows.push({
    name: 'Remembering and searching',
    status: !memory
      ? 'Off. Jarvis forgets what you tell it.'
      : searchReady
        ? 'Remembers what you tell it, finds your notes and documents'
        : 'Remembers what you tell it. Searching your notes needs a small download.',
    off: !memory,
    actions: (
      <>
        {memory && !searchReady && setUp('memory', 'Remembering and searching')}
        {toggle('Remembering and searching', memory, (on) => write('cc', 'memory.enabled', on))}
      </>
    ),
  })

  const sees = !!live?.endpoint?.vision
  // The on/off setting: remote_vision for a remote brain, mmproj ('' on, 'none' off) for a local one.
  const local = live?.config.engine === 'local'
  const picturesOn = local ? live?.config.mmproj !== 'none' : !!live?.config.remote_vision
  rows.push({
    name: 'Seeing pictures',
    status: sees ? 'Reads photos, receipts and screenshots' : picturesOn && brain ? "This brain can't read pictures." : 'Off. Jarvis only reads text.',
    off: !sees,
    actions:
      brain &&
      toggle('Seeing pictures', picturesOn, (on) =>
        put.mutate(
          { live: local ? { mmproj: on ? '' : 'none' } : { remote_vision: on } },
          { onError: (err) => toast.error(`Couldn't save: ${errorMessage(err)}`) },
        ),
      ),
  })

  const cams = underWay(job('cameras').state)
  const spots = underWay(job('detection').state)
  rows.push({
    name: 'Watching cameras',
    status: !cams
      ? 'Off. Needs a small download first.'
      : spots
        ? 'Spots people and packages at the door'
        : 'Watches your cameras. Spotting people needs a small download.',
    off: !cams,
    actions: (
      <>
        {(!cams || !spots) && (
          <Button size="sm" onClick={() => (cams ? installDetector() : installFFmpeg())} disabled={cameraInstalling} aria-label="Set up watching cameras">
            Set up
          </Button>
        )}
        <Link to="/devices" className={buttonStyles({ size: 'sm' })}>
          Add a camera
        </Link>
      </>
    ),
  })

  const groups: Record<Group, ReactNode> = {
    jobs: (
      <div className="space-y-4">
        {jobs && (
          <ModelCard title="Jobs" icon={ListChecks} description="What each part of Jarvis needs, and whether it has it.">
            <JobChecklist
              jobs={jobs}
              action={(def, j) =>
                !underWay(j.state) &&
                (def.id === 'cameras' ? (
                  // ffmpeg is an engine, not a catalog model: install it in place.
                  <Button size="sm" onClick={() => installFFmpeg()} disabled={cameraInstalling} aria-label={`Install ${def.title}`}>
                    Install
                  </Button>
                ) : (
                  <Button size="sm" onClick={() => showJob(def.id)} aria-label={`Set up ${def.title}`}>
                    Set up
                  </Button>
                ))
              }
            />
          </ModelCard>
        )}
        <FeatureModelsCard />
        <SpeechCard />
      </div>
    ),
    catalog: (
      <div className="space-y-4">
        {filter && (
          <Banner
            tone="primary"
            icon={<Filter size={16} />}
            actions={
              <Button size="sm" variant="ghost" icon={<X size={14} aria-hidden />} onClick={() => showJob(null)}>
                Show all
              </Button>
            }
          >
            Showing models for <strong>{filter.title}</strong>
          </Banner>
        )}
        <CatalogList onNeedsToken={setTokenReason} kinds={filter ? [filter.kind] : undefined} />
        <HfBrowser />
      </div>
    ),
    installed: <InstalledList />,
    hardware: <HardwarePanel />,
    engine: <LabelsEditor />,
    prompts: (
      <div className="space-y-4">
        <PromptProviderCard />
        <PromptEditorCard />
      </div>
    ),
    settings: (
      <div className="space-y-3">
        <ScreenSettings screens={SCREENS} q={SCREENS.includes(advanced) ? (params.get('q') ?? '').trim().toLowerCase() : ''} />
      </div>
    ),
  }

  return (
    <div className="mx-auto max-w-4xl">
      <PageHeader title="Jarvis's brain" description="What Jarvis thinks with, and what it can do." />

      <div className="space-y-6">
        <Card as="section" aria-label="Brain">
          <div className="flex flex-wrap items-center justify-between gap-4">
            <div className="flex items-center gap-4">
              <span aria-hidden className="flex size-12 shrink-0 items-center justify-center rounded-card bg-primary-soft text-primary">
                <BrainCircuit size={26} />
              </span>
              <div className="min-w-0">
                <p className="text-heading text-text">{brain?.name ?? 'No brain yet'}</p>
                <p data-testid="brain-status" className={cn('text-small font-medium', !brain || problem ? 'text-warning' : 'text-success')}>
                  {brainStatus}
                </p>
              </div>
            </div>
            <Button onClick={() => setChanging(!changing)} aria-expanded={changing}>
              {changing ? 'Cancel' : brain ? 'Change' : 'Choose a brain'}
            </Button>
          </div>
          {changing && (
            <div className="mt-5 border-t border-border pt-5">
              <BrainPicker current={brain?.id} onDone={() => setChanging(false)} />
            </div>
          )}
        </Card>

        {tokenReason && <HfTokenPrompt reason={`${tokenReason}. Save a token, then install again.`} onSaved={() => setTokenReason(null)} />}
        <InstallsList />

        <Card as="section" aria-labelledby="brain-can" className="py-2 md:py-2">
          <h2 id="brain-can" className="mt-3 mb-1 text-heading text-text">
            What Jarvis can do
          </h2>
          <ul className="divide-y divide-border">
            {rows.map((r) => (
              <li key={r.name} data-testid={`can-${r.name}`} className="flex items-center justify-between gap-4 py-3.5">
                <div className="min-w-0">
                  <p className="text-body font-semibold text-text">{r.name}</p>
                  <p className={cn('text-small', r.failed ? 'text-danger' : r.off ? 'text-warning' : 'text-text-muted')}>{r.status}</p>
                </div>
                {r.actions && <div className="flex shrink-0 items-center gap-2.5">{r.actions}</div>}
              </li>
            ))}
          </ul>
        </Card>

        <div ref={advancedRef} className="scroll-mt-4">
        <Card as="section" aria-label="Advanced" className="py-1 md:py-1">
          <button
            type="button"
            aria-expanded={open}
            onClick={() => {
              if (open) setQuery({ tab: null, job: null, advanced: null, q: null })
              setOpen(!open)
            }}
            className="flex min-h-14 w-full items-center justify-between gap-3 text-left"
          >
            <span className="text-body font-semibold text-text">Advanced</span>
            <span className="flex items-center gap-2 text-small text-text-muted">
              <span className="hidden sm:inline">{open ? 'Hide' : 'Models per job, library, hardware, engine settings, prompts'}</span>
              <ChevronDown size={16} aria-hidden className={cn('transition-transform duration-(--duration-hover)', open && 'rotate-180')} />
            </span>
          </button>
          {open && (
            <div className="space-y-4 pb-4">
              <div role="group" aria-label="Advanced settings" className="grid grid-cols-[repeat(auto-fill,minmax(15rem,1fr))] gap-3">
                {GROUPS.map((g) => (
                  <button
                    key={g.id}
                    type="button"
                    aria-pressed={group === g.id}
                    onClick={() => setQuery({ tab: g.id, job: g.id === 'catalog' ? params.get('job') : null })}
                    className={cn(
                      'flex flex-col gap-1 rounded-card border p-3.5 text-left transition-colors duration-(--duration-hover)',
                      group === g.id ? 'border-primary bg-primary-soft' : 'border-border hover:border-border-strong',
                    )}
                  >
                    <span className="text-body font-semibold text-text">{g.name}</span>
                    <span className="text-small text-text-muted">{g.line}</span>
                  </button>
                ))}
              </div>
              {groups[group]}
            </div>
          )}
        </Card>
        </div>
      </div>
    </div>
  )
}
