import DoctorChecks from '@/components/doctor/DoctorChecks'
import { Alert, Button } from '@/components/ui'
import { useDoctor, useRerunDoctor } from '@/hooks/useSetup'

/**
 * SetupProblems is the first run's silent check (S4): `jarvisd doctor` runs in the background and
 * this says something only when a check failed, as a sentence with a fix. The checks themselves,
 * with their commands, stay under Advanced.
 */
export default function SetupProblems() {
  const { data } = useDoctor()
  const rerun = useRerunDoctor()
  if (data?.status !== 'fail') return null
  return (
    <Alert tone="warning" title="Phones and speakers may not reach Jarvis yet" className="mb-4">
      <p>
        Jarvis works on this computer, but something on it is blocking other devices in your home. Setup can go on; ask
        whoever looks after this computer to open the way, then check again.
      </p>
      <div className="mt-3 flex flex-wrap items-center gap-3">
        <Button size="sm" loading={rerun.isPending} onClick={() => rerun.mutate()}>
          Check again
        </Button>
      </div>
      <details className="mt-3">
        <summary className="cursor-pointer text-small">Advanced: what failed and how to fix it</summary>
        <div className="mt-2">
          <DoctorChecks checks={data.checks} onlyProblems />
        </div>
      </details>
    </Alert>
  )
}
