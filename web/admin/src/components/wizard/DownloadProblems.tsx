import { Link } from 'react-router-dom'
import { BACKGROUND_JOBS, jobDef, jobFailure, jobFor } from '@/components/setup/jobs'
import { Alert } from '@/components/ui'
import { useSetupState } from '@/hooks/useSetup'

/**
 * DownloadProblems says so plainly when a download Jarvis's brain started in the background
 * (speech, voice, memory) failed, so a first run doesn't end on a voice that never arrives.
 */
export default function DownloadProblems() {
  const { data } = useSetupState()
  const failed = BACKGROUND_JOBS.map((id) => jobFor(data?.jobs, id)).filter((j) => j.state === 'failed')
  if (!failed.length) return null
  return (
    <Alert tone="danger" title="A download didn't finish" className="mb-4">
      <ul>
        {failed.map((j) => (
          <li key={j.job}>{`${jobDef(j.job)?.title}: ${jobFailure(j)}`}</li>
        ))}
      </ul>
      <p className="mt-2">
        Setup can go on without it.{' '}
        <Link to={`/admin/brain?job=${failed[0].job}`} className="underline underline-offset-2">
          Try again on Jarvis's brain page
        </Link>
      </p>
    </Alert>
  )
}
