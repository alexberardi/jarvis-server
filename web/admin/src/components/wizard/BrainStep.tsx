import BrainPicker from '@/components/brain/BrainPicker'
import { brainOf } from '@/components/brain/brain'
import { currentModels } from '@/components/models/logic'
import { BACKGROUND_JOBS, everythingRecommended } from '@/components/setup/jobs'
import { Button } from '@/components/ui'
import { useCatalog, useLabels, useStartInstall } from '@/hooks/useModelManager'
import { useSetupState } from '@/hooks/useSetup'
import { StepActions, StepHeader, StepLoading } from './StepFrame'

/**
 * BrainStep is first run's Jarvis's brain (S4): the five cards of the brain page. Once a brain is
 * chosen (or kept), voice and memory start downloading in the background with the models Jarvis
 * recommends, and the wizard moves on without waiting for them.
 */
export default function BrainStep({ onNext }: { onNext: () => void }) {
  const labels = useLabels()
  const catalog = useCatalog()
  const state = useSetupState()
  const start = useStartInstall()
  const current = brainOf(labels.data?.labels.find((l) => l.label === 'live')?.config)

  function chosen() {
    // Only once the setup state is in: without its jobs, a ready voice model would install again.
    if (catalog.data && state.data) {
      const items = everythingRecommended(catalog.data, state.data.jobs, currentModels(labels.data), BACKGROUND_JOBS)
      // Quietly, one after another: a failure shows on the brain page's What Jarvis can do, not here.
      void (async () => {
        for (const it of items) await start.mutateAsync(it.req).catch(() => {})
      })()
    }
    onNext()
  }

  return (
    <div className="space-y-5">
      <StepHeader title="Where should Jarvis do its thinking?">Pick one. You can change it any time.</StepHeader>
      {/* After the labels: the picker opens on the brain already chosen, if any. */}
      {labels.isLoading || state.isLoading ? <StepLoading>Looking at this computer</StepLoading> : <BrainPicker current={current?.id} onDone={chosen} />}
      <StepActions>
        {current ? (
          <Button onClick={chosen}>Keep {current.name}</Button>
        ) : (
          // The e2e sandbox and anyone not ready to choose: the brain page sets it later.
          <Button variant="ghost" onClick={onNext}>
            Skip for now
          </Button>
        )}
      </StepActions>
    </div>
  )
}
