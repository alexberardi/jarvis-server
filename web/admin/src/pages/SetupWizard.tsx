import { useState } from 'react'
import { Navigate, useNavigate } from 'react-router-dom'
import { useQueryClient } from '@tanstack/react-query'
import { Check } from 'lucide-react'
import { cn } from '@/lib/utils'
import { useAuth } from '@/hooks/useAuth'
import { setupKeys, useSetupState } from '@/hooks/useSetup'
import { getAllSettings, updateSetting } from '@/api/settings'
import { SIGNIN_RELAY, relayChange } from '@/components/wizard/privacy'
import AccountStep from '@/components/wizard/AccountStep'
import AgentStep from '@/components/wizard/AgentStep'
import BrainStep from '@/components/wizard/BrainStep'
import HomeStep from '@/components/wizard/HomeStep'
import SayHiStep from '@/components/wizard/SayHiStep'
import SetupProblems from '@/components/wizard/SetupProblems'
import { AuthLoading } from '@/components/auth/AuthScreen'
import { Card } from '@/components/ui'
import { STEPS, TITLES, idx, initialStep, isResumable, saveStep, serverStep, type Initial, type Step } from '@/components/wizard/steps'

/**
 * The steps as numbered pills (Main mockup): done ones are ticked and, from Jarvis's brain on,
 * can be revisited; You is behind us for good once the account exists.
 */
function Stepper({ step, onPick }: { step: Step; onPick: (s: Step) => void }) {
  const at = idx(step)
  return (
    <nav aria-label="Setup progress" className="mb-4">
      <ol aria-label="Setup steps" className="flex flex-wrap gap-1 text-small">
        {STEPS.map((s, i) => {
          const done = i < at
          const current = s === step
          const canPick = done && isResumable(s)
          return (
            <li key={s} className="flex">
              <button
                type="button"
                disabled={!canPick}
                onClick={() => onPick(s)}
                aria-current={current ? 'step' : undefined}
                className={cn(
                  'flex min-h-9 items-center gap-2 rounded-pill py-1 pr-3 pl-1 whitespace-nowrap',
                  'transition-colors duration-(--duration-hover)',
                  current ? 'bg-primary-soft font-medium text-text' : done ? 'text-text' : 'text-text-muted',
                  canPick && 'hover:bg-surface-alt',
                )}
              >
                <span
                  aria-hidden
                  className={cn(
                    'flex size-7 items-center justify-center rounded-pill text-small font-semibold',
                    current || done ? 'bg-primary text-on-primary' : 'bg-surface-alt text-text-muted',
                  )}
                >
                  {done ? <Check size={14} /> : i + 1}
                </span>
                {TITLES[s]}
              </button>
            </li>
          )
        })}
      </ol>
    </nav>
  )
}

/** First-run setup on jarvisd (docs/SIMPLE-SETUP.md S4: five steps). */
export default function SetupWizard({ needsSuperuser }: { needsSuperuser: boolean }) {
  const { state } = useAuth()
  const qc = useQueryClient()
  const navigate = useNavigate()
  const [initial, setStepState] = useState<Initial>(() => initialStep(needsSuperuser, state.isAuthenticated))
  // A new tab or browser: where the install is, from the server (A10 F9).
  const server = useSetupState(initial === 'server')
  const d = server.data
  let step: Step | null | 'wait' = initial === 'server' ? 'wait' : initial
  if (initial === 'server') {
    if (d?.superuser) step = serverStep(d.setup_step)
    else if (server.isError || (d && !server.isFetching)) step = null
    // Decided once: a later refetch (an install finishing) must not move the wizard.
    if (step !== 'wait') setStepState(step)
  }

  const go = (s: Step | null) => {
    saveStep(s)
    setStepState(s)
    // Any tab or browser resumes here (A10 F9).
    if (isResumable(s)) updateSetting('admin', 'setup.step', s).catch(() => {})
    // Each step reads the install as it is now (labels change as installs finish).
    void qc.invalidateQueries({ queryKey: setupKeys.state })
  }

  if (step === 'wait') return <AuthLoading label="Finding where setup left off" />
  // No `state.isLoading` gate: the session is restored synchronously, so isLoading is only
  // ever true during the setup call itself, and unmounting then wiped the You form and
  // the reason a refused setup gives (A10). AccountStep's button shows its own progress.
  if (!step) return <Navigate to={state.isAuthenticated ? '/' : '/login'} replace />
  // Past You without a session (it expired, or was signed out): sign in first.
  if (idx(step) > idx('you') && !state.isAuthenticated) return <Navigate to="/login" replace />

  const next = () => go(STEPS[Math.min(idx(step) + 1, STEPS.length - 1)])
  const back = () => go(STEPS[Math.max(idx(step) - 1, idx('brain'))])

  // Finishing is recorded for every tab and browser: sign-ins stop resuming the wizard.
  async function finish() {
    // Google and Microsoft sign-in through the project's relay, as Say hi's privacy line says;
    // an existing relay is kept, and Privacy can turn it off.
    try {
      const all = await qc.fetchQuery({ queryKey: ['settings'], queryFn: getAllSettings })
      const raw = all.services.find((s) => s.service_name === SIGNIN_RELAY.service)?.settings.find((s) => s.key === SIGNIN_RELAY.key)?.value
      const c = typeof raw === 'string' ? relayChange(raw, true, SIGNIN_RELAY) : null
      if (c) await updateSetting(c.service, c.key, c.value)
    } catch {
      // Finishing never blocks on it.
    }
    await updateSetting('admin', 'setup.completed', true).catch(() => {})
    saveStep(null)
    void qc.invalidateQueries({ queryKey: setupKeys.state })
    void navigate('/admin/dashboard', { replace: true })
  }

  return (
    <main className="flex min-h-dvh justify-center bg-background px-4 py-6 sm:items-center sm:py-10">
      <div className="w-full max-w-2xl">
        <div className="mb-3 flex flex-wrap items-baseline justify-between gap-x-4">
          <h1 className="text-subheading text-primary">Jarvis</h1>
          <p className="text-small text-text-muted">About 2 minutes. Everything else can wait until later.</p>
        </div>
        <Stepper step={step} onPick={go} />
        <SetupProblems />
        <Card className="md:p-6">
          {step === 'you' && (
            <AccountStep
              // The session now exists: go() refetches the superuser view of /api/setup/state.
              onCreated={() => go('brain')}
            />
          )}
          {step === 'brain' && <BrainStep onNext={next} />}
          {step === 'home' && <HomeStep onNext={next} onBack={back} />}
          {step === 'agent' && <AgentStep onNext={next} onBack={back} />}
          {step === 'hi' && <SayHiStep onFinish={() => void finish()} onBack={back} />}
        </Card>
      </div>
    </main>
  )
}
