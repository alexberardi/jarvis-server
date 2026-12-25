import { useInstallAction } from '@/components/models/useInstallAction'
import { jobDef, recommendedEntry, type ModelJobDef } from '@/components/setup/jobs'
import { useCatalog, usePutLabels } from '@/hooks/useModelManager'

const LLM = jobDef('llm') as ModelJobDef

/**
 * useLocalBrain is "On this computer": the recommended model, and the switch to it. Shared by the
 * brain cards and the brain-down banner's "Switch to this computer for now" (SIMPLE-SETUP N7).
 */
export function useLocalBrain() {
  const catalog = useCatalog()
  const put = usePutLabels()
  const { install } = useInstallAction()
  const local = recommendedEntry(LLM, catalog.data)

  /**
   * switchHere points live at the local model, or downloads it (progress shows in the setup
   * state's jobs) and the install points live at it when it lands; until then the current brain
   * answers. switchBack (background's engine now) marks the switch as for now, so the cloud brain
   * is offered back. False when nothing started.
   */
  async function switchHere(switchBack?: string): Promise<boolean> {
    if (!local) return false
    const forNow = switchBack ? { switch_back: switchBack } : {}
    if (local.installed) {
      await put.mutateAsync({ live: { engine: 'local', model: local.id, ...forNow }, background: { engine: 'shared' } })
      return true
    }
    // Background is shared only once the install started, so a refused one keeps the old model.
    if (!(await install({ catalog_id: local.id, assign: ['live'], with_mmproj: local.mmproj ? true : undefined }, 'the brain'))) {
      return false
    }
    await put.mutateAsync({ ...(switchBack ? { live: forNow } : {}), background: { engine: 'shared' } })
    return true
  }

  return { local, switchHere, put, loading: catalog.isLoading }
}
