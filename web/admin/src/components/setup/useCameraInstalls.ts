import { useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import { useInstallAction } from '@/components/models/useInstallAction'
import { useCatalog, useFetchEngine } from '@/hooks/useModelManager'
import { setupKeys } from '@/hooks/useSetup'
import { errorMessage } from '@/lib/errors'
import { isModelJob, jobDef, recommendedEntry } from './jobs'

/**
 * useCameraInstalls starts the Cameras step's two downloads (porch-feed D5), for the wizard and
 * the Models page alike: ffmpeg, which installs as an engine, and the detector model, a catalog
 * install assigned to the detector label.
 */
export function useCameraInstalls() {
  const qc = useQueryClient()
  const fetchEngine = useFetchEngine()
  const catalog = useCatalog()
  const { install, isPending } = useInstallAction()

  async function installFFmpeg(): Promise<boolean> {
    try {
      await fetchEngine.mutateAsync({ kind: 'ffmpeg', flavour: 'cpu' })
      toast.success('Installing camera monitoring')
      return true
    } catch (err) {
      toast.error(`Could not install camera monitoring: ${errorMessage(err)}`)
      return false
    } finally {
      qc.invalidateQueries({ queryKey: setupKeys.state })
    }
  }

  async function installDetector(): Promise<boolean> {
    const def = jobDef('detection')
    const entry = isModelJob(def) ? recommendedEntry(def, catalog.data) : undefined
    if (!entry) {
      toast.error('Could not install people and vehicle detection: no detector in the catalog')
      return false
    }
    const res = await install({ catalog_id: entry.id, assign: ['detector'] }, entry.display)
    qc.invalidateQueries({ queryKey: setupKeys.state })
    return res !== null
  }

  return { installFFmpeg, installDetector, ready: !!catalog.data, isPending: isPending || fetchEngine.isPending }
}
