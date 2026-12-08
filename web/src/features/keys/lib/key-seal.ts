/*
 * Adapted from kiss-kedaya/sub2api frontend/src/utils/apikeySeal.ts,
 * commit 77003c18e57a67d0236a7d418f176df52feb1c98 (LGPL-3.0).
 * The local sealing password and plaintext never enter the uploaded envelope.
 */
import type { TokenSecretEnvelope } from '../types'

const ITERATIONS = 600000
const SALT_BYTES = 16
const IV_BYTES = 12

function encode(bytes: Uint8Array): string {
  return btoa(Array.from(bytes, (byte) => String.fromCharCode(byte)).join(''))
}

function decode(value: string): Uint8Array<ArrayBuffer> {
  return Uint8Array.from(atob(value), (char) => char.charCodeAt(0))
}

function runtime(): Crypto {
  if (!globalThis.crypto?.subtle || !globalThis.crypto.getRandomValues) {
    throw new Error('This browser requires WebCrypto to seal API keys')
  }
  return globalThis.crypto
}

async function derive(
  password: string,
  salt: Uint8Array<ArrayBuffer>,
  usage: KeyUsage[],
  iterations = ITERATIONS
): Promise<CryptoKey> {
  if (!password) throw new Error('Enter your local sealing password')
  const subtle = runtime().subtle
  const material = new TextEncoder().encode(password)
  try {
    const base = await subtle.importKey('raw', material, 'PBKDF2', false, [
      'deriveKey',
    ])
    return await subtle.deriveKey(
      { name: 'PBKDF2', hash: 'SHA-256', iterations, salt },
      base,
      { name: 'AES-GCM', length: 256 },
      false,
      usage
    )
  } finally {
    material.fill(0)
  }
}

export async function sealKey(
  plaintext: string,
  password: string
): Promise<TokenSecretEnvelope> {
  if (!/^sk-[\x21-\x7e]{16,128}$/.test(plaintext)) {
    throw new Error('Enter a complete API key')
  }
  const crypto = runtime()
  const salt = crypto.getRandomValues(new Uint8Array(SALT_BYTES))
  const iv = crypto.getRandomValues(new Uint8Array(IV_BYTES))
  if (salt.every((byte) => byte === 0) || iv.every((byte) => byte === 0)) {
    throw new Error('Secure browser randomness is unavailable')
  }
  const key = await derive(password, salt, ['encrypt'])
  const bytes = new TextEncoder().encode(plaintext)
  try {
    const encrypted = new Uint8Array(
      await crypto.subtle.encrypt(
        { name: 'AES-GCM', iv, tagLength: 128 },
        key,
        bytes
      )
    )
    const body = new Uint8Array(IV_BYTES + encrypted.length)
    body.set(iv)
    body.set(encrypted, IV_BYTES)
    return {
      version: 1,
      kdf: {
        algo: 'PBKDF2-SHA256',
        iterations: ITERATIONS,
        salt: encode(salt),
      },
      sealed: encode(body),
    }
  } finally {
    bytes.fill(0)
  }
}

export async function openKey(
  envelope: TokenSecretEnvelope,
  password: string
): Promise<string> {
  let salt: Uint8Array<ArrayBuffer>
  let body: Uint8Array<ArrayBuffer>
  try {
    if (
      envelope?.version !== 1 ||
      envelope.kdf?.algo !== 'PBKDF2-SHA256' ||
      (envelope.kdf.iterations !== 310000 &&
        envelope.kdf.iterations !== ITERATIONS) ||
      typeof envelope.kdf.salt !== 'string' ||
      typeof envelope.sealed !== 'string' ||
      envelope.sealed.length > 2048
    ) {
      throw new Error()
    }
    salt = decode(envelope.kdf.salt)
    body = decode(envelope.sealed)
    if (salt.length !== SALT_BYTES || body.length < IV_BYTES + 16) {
      throw new Error()
    }
  } catch {
    throw new Error('The saved key envelope is invalid')
  }
  const key = await derive(password, salt, ['decrypt'], envelope.kdf.iterations)
  let plaintext: Uint8Array | undefined
  try {
    plaintext = new Uint8Array(
      await runtime().subtle.decrypt(
        { name: 'AES-GCM', iv: body.slice(0, IV_BYTES), tagLength: 128 },
        key,
        body.slice(IV_BYTES)
      )
    )
    const value = new TextDecoder('utf-8', { fatal: true }).decode(plaintext)
    if (!/^sk-[\x21-\x7e]{16,128}$/.test(value)) throw new Error()
    return value
  } catch {
    throw new Error(
      'The sealing password is incorrect or the saved key was changed'
    )
  } finally {
    plaintext?.fill(0)
    body.fill(0)
  }
}
