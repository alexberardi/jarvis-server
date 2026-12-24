import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { toast } from 'sonner'
import { checkBrain, getBrainEstimate, getBrainProviders, type BrainCheck } from '@/api/brain'
import { Button, Input, Select } from '@/components/ui'
import { useInstallAction } from '@/components/models/useInstallAction'
import { jobDef, recommendedEntry, type ModelJobDef } from '@/components/setup/jobs'
import { useCatalog, usePutLabels } from '@/hooks/useModelManager'
import { errorMessage } from '@/lib/errors'
import { cn } from '@/lib/utils'
import { CARDS, cardOf, cloudLabels, money, otherLabels, type CardId } from './brain'

const LLM = jobDef('llm') as ModelJobDef

/**
 * BrainPicker is the five brain cards (docs/SIMPLE-SETUP.md S3): Claude, ChatGPT and Gemini take
 * a key, checked before it is saved, with the model list and an estimate of the bill; On this
 * computer runs (or downloads) the recommended model; Another computer takes an address. Saving
 * goes through the labels write path. Shared with the first run (#66).
 */
export default function BrainPicker({ current, onDone }: { current?: CardId; onDone?: () => void }) {
  const [pick, setPick] = useState<CardId>(current ?? 'claude')
  const [key, setKey] = useState('')
  const [address, setAddress] = useState('')
  const [check, setCheck] = useState<BrainCheck | null>(null)
  const [model, setModel] = useState('')
  const [checking, setChecking] = useState(false)
  const providers = useQuery({ queryKey: ['brain-providers'], queryFn: getBrainProviders, staleTime: 5 * 60_000 })
  const catalog = useCatalog()
  const put = usePutLabels()
  const { install } = useInstallAction()
  const card = cardOf(pick)
  const preset = providers.data?.providers.find((p) => p.id === pick)
  const local = recommendedEntry(LLM, catalog.data)
  const runsWell = local?.fit.verdict === 'fits'
  const ok = check?.ok ? check : null
  const estimate = useQuery({
    queryKey: ['brain-estimate', model, ok?.background_model],
    queryFn: () => getBrainEstimate(model, ok?.background_model || model),
    enabled: card.cloud && !!ok && !!model,
  })

  function choose(id: CardId) {
    setPick(id)
    setCheck(null)
    setModel('')
  }

  async function runCheck() {
    setChecking(true)
    try {
      const res = await checkBrain(pick === 'other' ? { provider: 'other', url: address.trim() } : { provider: pick, key: key.trim() })
      setCheck(res)
      setModel(res.model || res.models?.[0]?.id || '')
    } catch (err) {
      setCheck({ ok: false, reason: errorMessage(err), models: null })
    } finally {
      setChecking(false)
    }
  }

  async function save() {
    try {
      if (pick === 'local') {
        if (!local) return
        if (local.installed) {
          await put.mutateAsync({ live: { engine: 'local', model: local.id }, background: { engine: 'shared' } })
        } else {
          // The install points live at the model when it lands; until then the current brain answers.
          // Background is shared only once the install started, so a refused one keeps the old model.
          if (!(await install({ catalog_id: local.id, assign: ['live'], with_mmproj: local.mmproj ? true : undefined }, 'the brain'))) return
          await put.mutateAsync({ background: { engine: 'shared' } })
        }
      } else if (ok) {
        await put.mutateAsync(card.cloud ? cloudLabels(ok, model, key.trim(), preset?.context ?? 0) : otherLabels(ok, model))
      } else {
        return
      }
      toast.success(`Jarvis now thinks with ${card.name}`)
      onDone?.()
    } catch (err) {
      toast.error(`Couldn't switch to ${card.name}: ${errorMessage(err)}`)
    }
  }

  const ready = pick === 'local' ? !!local : !!ok && !!model

  return (
    <div className="space-y-4">
      <div role="group" aria-label="Where Jarvis does its thinking" className="grid grid-cols-[repeat(auto-fill,minmax(10.5rem,1fr))] gap-3">
        {CARDS.map((c) => (
          <button
            key={c.id}
            type="button"
            aria-pressed={pick === c.id}
            onClick={() => choose(c.id)}
            className={cn(
              'flex min-h-28 flex-col items-start gap-1.5 rounded-card border-2 p-4 text-left',
              'transition-colors duration-(--duration-hover) focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary',
              pick === c.id ? 'border-primary bg-primary-soft' : 'border-border bg-surface hover:border-border-strong',
            )}
          >
            <span className="text-body font-semibold text-text">{c.name}</span>
            <span className="text-small text-text-muted">{c.line}</span>
            {c.id === 'local' && runsWell && (
              <span className="mt-auto rounded-pill bg-success-soft px-2 py-0.5 text-small font-medium text-success">
                Recommended for this computer
              </span>
            )}
          </button>
        ))}
      </div>

      <div className="space-y-3 rounded-card bg-surface-alt p-4 md:p-5">
        {card.cloud && (
          <>
            <Input
              type="password"
              autoComplete="off"
              label={`Paste your ${card.name} key`}
              value={key}
              onChange={(e) => {
                setKey(e.target.value)
                setCheck(null)
              }}
            />
            <div className="flex flex-wrap items-center gap-x-5 gap-y-2">
              <Button onClick={runCheck} loading={checking} disabled={!key.trim()}>
                Check key
              </Button>
              {preset && (
                <a href={preset.key_url} target="_blank" rel="noreferrer" className="text-small text-primary underline underline-offset-2">
                  How to get a key
                </a>
              )}
            </div>
          </>
        )}

        {pick === 'other' && (
          <>
            <Input
              label="Address of the other computer"
              placeholder="192.168.1.50"
              value={address}
              onChange={(e) => {
                setAddress(e.target.value)
                setCheck(null)
              }}
            />
            <Button onClick={runCheck} loading={checking} disabled={!address.trim()}>
              Look for it
            </Button>
          </>
        )}

        {check && !check.ok && (
          <p role="alert" className="text-small text-danger">
            {check.reason || "That didn't work. Check it and try again."}
          </p>
        )}

        {ok && (
          <>
            <p role="status" className="text-small font-semibold text-success">
              {card.cloud
                ? 'Key works.'
                : `Found ${ok.server === 'ollama' ? 'Ollama' : 'a server'} with ${ok.models?.length ?? 0} ${ok.models?.length === 1 ? 'model' : 'models'}.`}
            </p>
            <Select label="Model" value={model} onValueChange={setModel} options={(ok.models ?? []).map((m) => ({ value: m.id, label: m.id }))} />
          </>
        )}

        {card.cloud && ok && estimate.data?.known && estimate.data.monthly_usd !== null && (
          <div className="space-y-1 rounded-card border border-border bg-surface p-4">
            <div className="flex flex-wrap items-baseline justify-between gap-3">
              <span className="text-small font-semibold text-text">What it might cost</span>
              <span className="text-heading text-text">
                {money(estimate.data.monthly_usd)} <span className="text-small font-normal text-text-muted">a month</span>
              </span>
            </div>
            <p className="text-small text-text-muted">
              For a home that, each day, asks {estimate.data.day.questions} questions, runs {estimate.data.day.errands}{' '}
              {estimate.data.day.errands === 1 ? 'errand' : 'errands'} and {estimate.data.day.skills} skills or routines. An estimate from{' '}
              {card.name}'s published prices; you pay {card.name} directly.
            </p>
          </div>
        )}

        {card.cloud && (
          <p className="text-small text-text-muted">
            Your conversations go to {card.name} to be answered. Voice and everything else stay on this computer.
          </p>
        )}

        {pick === 'local' &&
          (local ? (
            <>
              <p className="text-body font-semibold text-text">
                {runsWell ? 'This computer can run Jarvis well.' : 'This computer can run Jarvis, but answers may be slow.'}
              </p>
              <p className="text-small text-text-muted">
                {local.installed
                  ? 'Its brain is already downloaded. Nothing you say leaves this computer.'
                  : `Jarvis will download its brain (about ${Math.max(1, Math.round(local.size / 1e9))} GB) and switch to it when it is done. Nothing you say leaves this computer.`}
              </p>
            </>
          ) : (
            <p className="text-small text-text-muted">
              {catalog.isLoading ? 'Checking this computer…' : "This computer can't run a brain of its own. Pick another card."}
            </p>
          ))}
      </div>

      <div className="flex justify-end">
        <Button variant="primary" onClick={save} disabled={!ready} loading={put.isPending}>
          Use {card.name}
        </Button>
      </div>
    </div>
  )
}
