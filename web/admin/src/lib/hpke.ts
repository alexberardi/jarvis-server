import { gcm } from '@noble/ciphers/aes.js'
import { x25519 } from '@noble/curves/ed25519.js'
import { expand, extract } from '@noble/hashes/hkdf.js'
import { sha256 } from '@noble/hashes/sha2.js'
import { concatBytes, utf8ToBytes } from '@noble/hashes/utils.js'

/*
 * HPKE base mode (RFC 9180), DHKEM(X25519, HKDF-SHA256) / HKDF-SHA256 / AES-128-GCM, one message
 * per seal: how the browser seals an add-on's values to its node's key, so jarvisd only relays
 * them (docs/SETUP-PARITY.md Q1). The node's half is internal/agent/nodesettings/sealed.go; both
 * read testdata/hpke_golden.json. In plain JavaScript because WebCrypto is missing where most
 * homes open Jarvis: http://<its address>, not a secure context.
 */

export const SEALED_INFO = 'jarvis sealed secrets v1'

const VERSION = utf8ToBytes('HPKE-v1')
const KEM = concatBytes(utf8ToBytes('KEM'), Uint8Array.of(0, 0x20))
const SUITE = concatBytes(utf8ToBytes('HPKE'), Uint8Array.of(0, 0x20, 0, 1, 0, 1))
const NONE = new Uint8Array()

const labeledExtract = (suite: Uint8Array, salt: Uint8Array, label: string, ikm: Uint8Array) =>
  extract(sha256, concatBytes(VERSION, suite, utf8ToBytes(label), ikm), salt)

const labeledExpand = (suite: Uint8Array, prk: Uint8Array, label: string, info: Uint8Array, length: number) =>
  expand(sha256, prk, concatBytes(Uint8Array.of(length >> 8, length & 255), VERSION, suite, utf8ToBytes(label), info), length)

/** hpkeKey is the message's AES-128 key and nonce, the same on both sides of the exchange `dh`. */
export function hpkeKey(dh: Uint8Array, enc: Uint8Array, recipient: Uint8Array, info: Uint8Array): { key: Uint8Array; nonce: Uint8Array } {
  const shared = labeledExpand(KEM, labeledExtract(KEM, NONE, 'eae_prk', dh), 'shared_secret', concatBytes(enc, recipient), 32)
  const context = concatBytes(Uint8Array.of(0), labeledExtract(SUITE, NONE, 'psk_id_hash', NONE), labeledExtract(SUITE, NONE, 'info_hash', info))
  const secret = labeledExtract(SUITE, shared, 'secret', NONE)
  return { key: labeledExpand(SUITE, secret, 'key', context, 16), nonce: labeledExpand(SUITE, secret, 'base_nonce', context, 12) }
}

export const toBase64 = (b: Uint8Array) => btoa(Array.from(b, (x) => String.fromCharCode(x)).join(''))
export const fromBase64 = (s: string) => Uint8Array.from(atob(s), (c) => c.charCodeAt(0))

/** hpkeSeal seals plaintext to a base64 X25519 public key; both results are base64. */
export function hpkeSeal(publicKey: string, info: string, aad: string, plaintext: string): { enc: string; ciphertext: string } {
  const recipient = fromBase64(publicKey)
  const ephemeral = x25519.keygen()
  // Throws on a low-order public key, whose shared secret anyone could know.
  const dh = x25519.getSharedSecret(ephemeral.secretKey, recipient)
  const { key, nonce } = hpkeKey(dh, ephemeral.publicKey, recipient, utf8ToBytes(info))
  const sealed = gcm(key, nonce, utf8ToBytes(aad)).encrypt(utf8ToBytes(plaintext))
  return { enc: toBase64(ephemeral.publicKey), ciphertext: toBase64(sealed) }
}

/** randomId is a request id that needs no secure context (crypto.randomUUID does). */
export function randomId(): string {
  return Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, '0')).join('')
}
