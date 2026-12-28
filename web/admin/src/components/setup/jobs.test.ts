import { describe, expect, it } from 'vitest'
import type { SetupJob } from '@/api/auth'
import type { CatalogEntry, CatalogResponse } from '@/api/llm'
import {
  JOBS,
  defaultChoice,
  BACKGROUND_JOBS,
  everythingRecommended,
  jobDef,
  jobFailure,
  jobFor,
  jobOptions,
  jobStateText,
  joinTitles,
  missingRequired,
  requestFor,
  voiceInfo,
  groupVoices,
} from './jobs'
import type { ModelJobDef } from './jobs'

const modelJob = (id: string) => jobDef(id) as ModelJobDef

const fit = { verdict: 'fits', needed_mb: 1, context: 0, kv_estimated: false }
const e = (id: string, kind: string, over: Partial<CatalogEntry> = {}): CatalogEntry => ({
  id,
  display: id,
  kind,
  file: id,
  size: 100,
  sha256: '',
  fit,
  installed: false,
  ...over,
})

const catalog: CatalogResponse = {
  models: [
    e('qwen3-4b', 'llm'),
    e('qwen3.5-9b', 'llm', { mmproj: 'qwen3.5-9b-mmproj' }),
    e('qwen3.5-9b-mmproj', 'mmproj'),
    e('whisper-base.en', 'stt'),
    e('whisper-small.en', 'stt'),
    e('kokoro', 'tts'),
    e('eres2net', 'speaker'),
    e('minilm', 'embedding'),
  ],
  recommended: {
    live: 'qwen3.5-9b',
    background: 'qwen3.5-9b',
    stt: 'whisper-small.en',
    tts: 'kokoro',
    speaker: 'eres2net',
    embeddings: 'minilm',
  },
  hardware: { os: 'linux', arch: 'amd64', devices: [], sources: [], flavour: 'cuda', detected_at: '' },
  residents: null,
}

const job = (id: string, state: string, over: Partial<SetupJob> = {}): SetupJob => ({
  ...jobFor(undefined, jobDef(id)!.id),
  state,
  ...over,
})

describe('model jobs (AD3b)', () => {
  it('pre-fills a step: in use, then downloading, then recommended', () => {
    const llm = modelJob('llm')
    expect(defaultChoice(llm, catalog, {}, job('llm', 'missing'))).toBe('qwen3.5-9b')
    expect(
      defaultChoice(llm, catalog, {}, job('llm', 'downloading', { install: { id: 1, model_id: 'qwen3-4b', state: 'running', phase: 'model', bytes_done: 1, bytes_total: 2 } })),
    ).toBe('qwen3-4b')
    expect(defaultChoice(modelJob('stt'), catalog, { stt: 'whisper-base.en' }, job('stt', 'ready'))).toBe('whisper-base.en')
  })

  it('offers only what this machine runs: no unavailable or too-big MLX builds, the MLX ones first (#354)', () => {
    const llm = modelJob('llm')
    const tooBig = { ...fit, verdict: 'too_big' }
    const cat: CatalogResponse = {
      ...catalog,
      models: [
        e('linux-mlx', 'llm', { directory: true, unavailable: 'Apple Silicon only' }),
        e('qwen3-4b', 'llm'),
        e('big-mlx', 'llm', { directory: true, fit: tooBig }),
        e('big-gguf', 'llm', { fit: tooBig }),
        e('small-mlx', 'llm', { directory: true }),
      ],
      recommended: {},
    }
    expect(jobOptions(llm, cat).map((m) => m.id)).toEqual(['small-mlx', 'qwen3-4b', 'big-gguf'])
    // No recommendation: the first entry it offers, never an unavailable one.
    expect(defaultChoice(llm, cat, {}, job('llm', 'missing'))).toBe('small-mlx')
    expect(defaultChoice(llm, { ...cat, recommended: { live: 'linux-mlx' } }, {}, job('llm', 'missing'))).toBe('small-mlx')
  })

  it('installs an llm with its projector, and for background while it has no model', () => {
    const llm = modelJob('llm')
    const nine = catalog.models[1]
    expect(requestFor(llm, nine, {})).toEqual({ catalog_id: 'qwen3.5-9b', assign: ['live', 'background'], with_mmproj: true })
    expect(requestFor(llm, nine, { background: 'qwen3-14b' }).assign).toEqual(['live'])
  })

  it('"install everything" covers the jobs nothing is on the way for, one install per model', () => {
    const jobs = [job('llm', 'missing'), job('stt', 'downloading'), job('voice', 'ready'), job('speaker', 'failed'), job('memory', 'missing')]
    const all = everythingRecommended(catalog, jobs, {})
    expect(all.map((a) => a.req)).toEqual([
      { catalog_id: 'qwen3.5-9b', assign: ['live', 'background'], with_mmproj: true },
      { catalog_id: 'eres2net', assign: ['speaker'] },
      { catalog_id: 'minilm', assign: ['embeddings'] },
    ])
  })

  it('the first run downloads only voice and memory in the background (S4)', () => {
    const jobs = [job('llm', 'missing'), job('stt', 'missing'), job('voice', 'ready'), job('speaker', 'missing'), job('memory', 'missing')]
    expect(everythingRecommended(catalog, jobs, {}, BACKGROUND_JOBS).map((a) => a.req.assign)).toEqual([['stt'], ['embeddings']])
  })

  it('"install everything" never installs the camera downloads, which are opt-in (porch-feed D5)', () => {
    const withDetector = {
      ...catalog,
      models: [...catalog.models, e('yolox-tiny', 'detector')],
      recommended: { ...catalog.recommended, detector: 'yolox-tiny' },
    }
    const jobs = [job('llm', 'ready'), job('stt', 'ready'), job('voice', 'ready'), job('speaker', 'ready'), job('memory', 'ready'),
      job('cameras', 'missing'), job('detection', 'missing')]
    expect(everythingRecommended(withDetector, jobs, {})).toEqual([])
  })

  it('names what voice still lacks', () => {
    const jobs = [job('llm', 'downloading'), job('stt', 'failed'), job('voice', 'missing'), job('speaker', 'missing'), job('memory', 'missing')]
    expect(missingRequired(jobs).map((d) => d.id)).toEqual(['stt', 'voice'])
    expect(joinTitles(missingRequired(jobs).map((d) => d.title))).toBe('Speech-to-text and Voice')
    expect(joinTitles(['a', 'b', 'c'])).toBe('a, b and c')
    expect(missingRequired(undefined)).toEqual([])
  })

  it('words the checklist', () => {
    const dl = job('llm', 'downloading', { install: { id: 1, model_id: 'x', state: 'running', phase: 'model', bytes_done: 42, bytes_total: 100 } })
    expect(jobStateText(dl)).toBe('Downloading 42%')
    expect(jobStateText(job('memory', 'missing'), true)).toBe('Skipped')
    expect(jobStateText(job('memory', 'missing'))).toBe('Not set up')
    expect(JOBS.filter((j) => j.required).map((j) => j.id)).toEqual(['llm', 'stt', 'voice'])
  })

  it('words a failed download plainly, with its error', () => {
    const install = { id: 1, model_id: 'kokoro', state: 'failed', phase: 'model', bytes_done: 0, bytes_total: 0 }
    expect(jobFailure(job('voice', 'failed', { install: { ...install, error: 'checksum mismatch' } }))).toBe('Download failed: checksum mismatch')
    expect(jobFailure(job('voice', 'failed', { install }))).toBe('Download failed.')
    expect(jobFailure(job('voice', 'failed'))).toBe('Download failed.')
    expect(jobFailure(job('voice', 'missing'))).toBeNull()
    expect(jobFailure(job('voice', 'ready'))).toBeNull()
  })

  it('reads Kokoro voice names', () => {
    expect(voiceInfo('bm_george')).toEqual({ language: 'British English', gender: 'male', name: 'George' })
    expect(voiceInfo('af_heart').gender).toBe('female')
    expect(groupVoices(['af_heart', 'bm_george', 'af_bella']).map((g) => [g.language, g.voices.length])).toEqual([
      ['American English', 2],
      ['British English', 1],
    ])
  })
})
