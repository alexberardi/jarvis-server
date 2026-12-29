import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { gcm } from '@noble/ciphers/aes.js'
import { x25519 } from '@noble/curves/ed25519.js'
import { fromBase64, hpkeKey, hpkeSeal, randomId, SEALED_INFO } from './hpke'

// The vector the agent tests against too (internal/agent/nodesettings), made by Go's crypto/hpke.
const golden = JSON.parse(readFileSync(resolve(import.meta.dirname, '../../../../internal/agent/nodesettings/testdata/hpke_golden.json'), 'utf8')) as Record<string, string>
const text = (s: string) => Uint8Array.from(new TextEncoder().encode(s))

function open(privateKey: string, enc: string, ciphertext: string, info: string, aad: string): string {
  const secret = fromBase64(privateKey)
  const e = fromBase64(enc)
  const { key, nonce } = hpkeKey(x25519.getSharedSecret(secret, e), e, x25519.getPublicKey(secret), text(info))
  return new TextDecoder().decode(gcm(key, nonce, text(aad)).decrypt(fromBase64(ciphertext)))
}

describe('hpke', () => {
  it("opens the agent's golden vector", () => {
    expect(golden.info).toBe(SEALED_INFO)
    expect(open(golden.recipient_private_key, golden.enc, golden.ciphertext, golden.info, golden.aad)).toBe(golden.plaintext)
  })

  it('seals so that only that key, for that node, opens it', () => {
    const a = hpkeSeal(golden.recipient_public_key, SEALED_INFO, 'pc1', 'ключ')
    expect(open(golden.recipient_private_key, a.enc, a.ciphertext, SEALED_INFO, 'pc1')).toBe('ключ')
    expect(() => open(golden.recipient_private_key, a.enc, a.ciphertext, SEALED_INFO, 'pc2')).toThrow()
    // A fresh key each time: the same value never looks the same twice.
    expect(hpkeSeal(golden.recipient_public_key, SEALED_INFO, 'pc1', 'ключ').ciphertext).not.toBe(a.ciphertext)
  })

  it('refuses a key that is not one', () => {
    expect(() => hpkeSeal(btoa('\0'.repeat(32)), SEALED_INFO, 'pc1', 'x')).toThrow()
    expect(() => hpkeSeal('AAAA', SEALED_INFO, 'pc1', 'x')).toThrow()
  })

  it('makes request ids without a secure context', () => {
    expect(randomId()).toMatch(/^[0-9a-f]{32}$/)
    expect(randomId()).not.toBe(randomId())
  })
})
