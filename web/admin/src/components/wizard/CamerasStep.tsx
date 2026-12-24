import { useState } from 'react'
import { Cctv } from 'lucide-react'
import { jobFor, jobStateText, underWay } from '@/components/setup/jobs'
import { useCameraInstalls } from '@/components/setup/useCameraInstalls'
import { Button } from '@/components/ui'
import { useSetupState } from '@/hooks/useSetup'
import { Option } from './ComputerStep'
import { StepActions, StepHeader } from './StepFrame'

/**
 * CamerasStep is the wizard's optional Cameras step (docs/cc/porch-feed.md D5): "monitor your
 * cameras" installs ffmpeg only, and under it, as its own choice, people and vehicle detection
 * installs the detector model. Choices already installed or downloading show as such and stay
 * on. Continue starts what was newly chosen and moves on; the downloads carry on, shown in the
 * Done step's checklist. The Models page offers the same two later.
 */
export default function CamerasStep({ onNext, onBack }: { onNext: () => void; onBack: () => void }) {
  const setup = useSetupState()
  const cams = jobFor(setup.data?.jobs, 'cameras')
  const det = jobFor(setup.data?.jobs, 'detection')
  const camsOn = underWay(cams.state)
  const detOn = underWay(det.state)
  const [monitor, setMonitor] = useState(camsOn)
  const [detect, setDetect] = useState(detOn)
  const { installFFmpeg, installDetector, ready, isPending } = useCameraInstalls()
  const [busy, setBusy] = useState(false)

  const wantFFmpeg = monitor && !camsOn
  const wantDetector = detect && !detOn
  const anything = monitor || camsOn

  async function next() {
    setBusy(true)
    try {
      if (wantFFmpeg && !(await installFFmpeg())) return
      if (wantDetector && !(await installDetector())) return
      onNext()
    } finally {
      setBusy(false)
    }
  }

  const state = (id: 'cameras' | 'detection') => {
    const job = id === 'cameras' ? cams : det
    return underWay(job.state) || job.state === 'failed' ? ` ${jobStateText(job)}.` : ''
  }

  return (
    <div className="space-y-5">
      <StepHeader icon={<Cctv size={22} />} title="Cameras">
        Optional. When a camera sees movement out front, Jarvis looks at its video on your Jarvis server and
        keeps track of who and what was there. Nothing goes to the cloud. You can do this later on the{' '}
        <strong className="font-medium text-text">Jarvis's brain</strong> page.
      </StepHeader>

      <div className="space-y-3">
        <Option
          checked={monitor || camsOn}
          disabled={camsOn}
          onChange={(v) => {
            setMonitor(v)
            if (!v) setDetect(false)
          }}
          title="Monitor my cameras"
          note={`Downloads FFmpeg (about 2 MB) to read the cameras' video.${state('cameras')}`}
        />
        {(monitor || camsOn) && (
          <div className="pl-3 sm:pl-7">
            <Option
              checked={detect || detOn}
              disabled={detOn}
              onChange={setDetect}
              title="People and vehicle detection"
              note={`Finds people, vehicles and animals in the video (a 20 MB model). Without it, nothing is watched.${state('detection')}`}
            />
          </div>
        )}
      </div>

      <StepActions back={<Button onClick={onBack}>Back</Button>}>
        <Button variant="primary" onClick={next} disabled={busy || isPending || (wantDetector && !ready)}>
          {wantFFmpeg || wantDetector ? 'Install and continue' : anything ? 'Continue' : 'Skip for now'}
        </Button>
      </StepActions>
    </div>
  )
}
