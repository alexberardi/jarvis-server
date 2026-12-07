import { useEffect, useState } from 'react'
import { UserRound } from 'lucide-react'
import { facePicture } from '@/api/faces'

/**
 * FacePicture is a guest's or stranger's face crop, fetched with the session's token (an <img>
 * can't send it). Members' faces have no picture: their face_id is 0, or the fetch 404s, and a
 * plain icon stands in.
 */
export default function FacePicture({ hh, faceId, label, size = 64 }: { hh: string; faceId: number; label: string; size?: number }) {
  const [url, setUrl] = useState<string | null>(null)
  const [failed, setFailed] = useState(false)

  useEffect(() => {
    if (!faceId) return
    const ctl = new AbortController()
    let made: string | null = null
    facePicture(hh, faceId, ctl.signal)
      .then((blob) => {
        made = URL.createObjectURL(blob)
        setUrl(made)
      })
      .catch(() => !ctl.signal.aborted && setFailed(true))
    return () => {
      ctl.abort()
      if (made) URL.revokeObjectURL(made)
    }
  }, [hh, faceId])

  const box = 'shrink-0 overflow-hidden rounded-control border border-border bg-surface-alt'
  if (!url)
    return (
      <div role="img" aria-label={label} className={`${box} flex items-center justify-center text-text-muted`} style={{ width: size, height: size }}>
        <UserRound size={size / 2.5} aria-hidden className={!faceId || failed ? '' : 'animate-pulse'} />
      </div>
    )
  return <img src={url} alt={label} width={size} height={size} className={`${box} object-cover`} style={{ width: size, height: size }} />
}
