import { describe, expect, it } from 'vitest'
import type { LabelConfig } from '@/api/llm'
import { brainOf, cloudLabels, money, otherLabels } from './brain'

const cfg = (c: Partial<LabelConfig>) => c as LabelConfig

describe('brainOf', () => {
  it('names the card a label runs on', () => {
    expect(brainOf(cfg({ engine: 'remote', remote_url: 'https://api.anthropic.com' }))?.id).toBe('claude')
    expect(brainOf(cfg({ engine: 'remote', remote_url: 'https://api.openai.com/v1' }))?.id).toBe('chatgpt')
    expect(brainOf(cfg({ engine: 'remote', remote_url: 'https://generativelanguage.googleapis.com/v1beta/openai' }))?.id).toBe('gemini')
    expect(brainOf(cfg({ engine: 'remote', remote_url: 'http://192.168.1.50:11434/v1' }))?.id).toBe('other')
    expect(brainOf(cfg({ engine: 'local', model: 'qwen3-8b' }))?.id).toBe('local')
  })

  it('is null when nothing runs', () => {
    expect(brainOf(undefined)).toBeNull()
    expect(brainOf(cfg({ engine: 'off' }))).toBeNull()
    expect(brainOf(cfg({ engine: 'local', model: '' }))).toBeNull()
    expect(brainOf(cfg({ engine: 'remote', remote_url: '' }))).toBeNull()
  })
})

describe('the card writes', () => {
  const check = {
    ok: true,
    url: 'https://api.anthropic.com',
    api: 'anthropic',
    models: [{ id: 'claude-sonnet-5-5', context: 1000 }, { id: 'claude-haiku-5-5' }],
    model: 'claude-sonnet-5-5',
    background_model: 'claude-haiku-5-5',
  }

  it('a cloud card sets live and background remote, with the key and the cheaper background model', () => {
    const body = cloudLabels(check, 'claude-sonnet-5-5', 'sk-1', 500)
    expect(body.live).toMatchObject({ engine: 'remote', remote_url: check.url, remote_api: 'anthropic', remote_model: 'claude-sonnet-5-5', remote_api_key: 'sk-1', remote_vision: true, context: 1000 })
    expect(body.background).toMatchObject({ engine: 'remote', remote_model: 'claude-haiku-5-5', remote_api_key: 'sk-1', remote_vision: true, context: 500 })
  })

  it('another computer clears the key and shares live with background', () => {
    const body = otherLabels({ ok: true, url: 'http://h:11434/v1', api: 'openai', models: [{ id: 'qwen3:14b', context: 32768 }] }, 'qwen3:14b')
    expect(body.live).toMatchObject({ engine: 'remote', remote_url: 'http://h:11434/v1', remote_model: 'qwen3:14b', remote_api_key: '', remote_vision: false, context: 32768 })
    expect(body.background).toEqual({ engine: 'shared' })
  })
})

it('money reads dollars a month', () => {
  expect(money(0.4)).toBe('under $1')
  expect(money(12.6)).toBe('$13')
})
