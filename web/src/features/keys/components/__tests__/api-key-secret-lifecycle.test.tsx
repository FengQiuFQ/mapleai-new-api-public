/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { webcrypto } from 'node:crypto'

import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { openKey } from '../../lib/key-seal'
import type { ApiKey, TokenSecretEnvelope } from '../../types'
import { ApiKeyCell } from '../api-keys-cells'
import { ApiKeysProvider, useApiKeys } from '../api-keys-provider'

const RAW = 'sk-protocol-fixture-0123456789abcdef'
const LOCAL_PASSWORD = 'protocol fixture password'
const LOGIN_PASSWORD = 'fixture sign-in password'
const ENVELOPE: TokenSecretEnvelope = {
  version: 1,
  kdf: {
    algo: 'PBKDF2-SHA256',
    iterations: 310000,
    salt: 'AQIDBAUGBwgJCgsMDQ4PEA==',
  },
  sealed:
    'ERITFBUWFxgZGhsc5E/7Fqt60jXx6sXkinbIYvEiScX0ufDaAunBBQmUM7HhHHyvw3M2slzvXa7KH6fAj93AEQ==',
}
const TOKEN: ApiKey = {
  id: 7,
  name: 'production',
  key: '****cdef',
  status: 1,
  remain_quota: 0,
  used_quota: 0,
  unlimited_quota: true,
  expired_time: -1,
  created_time: 1,
  accessed_time: 0,
  group: 'default',
  auto_groups: [],
  cross_group_retry: false,
  model_limits_enabled: false,
  model_limits: '',
  allow_ips: '',
  allow_user_quota_query: true,
  has_sealed_secret: true,
  seal_auth_factor: 'password',
  legacy_key_available: false,
  credential_version: 3,
}

type RequestRecord = {
  method: string
  path: string
  data?: unknown
  proof?: string
}
let requests: RequestRecord[] = []
let token = { ...TOKEN }
let action = 'read'
let client: QueryClient | undefined

function signIn(id = 1, sid = 'fixture-session', subsiteID = 0) {
  useAuthStore.getState().auth.setBundle({
    user: { id, username: `fixture-${id}`, role: 1, subsite_id: subsiteID },
    access_token: 'fixture-access-token',
    token_type: 'Bearer',
    access_expires_at: Math.floor(Date.now() / 1000) + 1000,
    session: {
      sid,
      current: true,
      login_method: 'password',
      ip: '192.0.2.1',
      user_agent: 'fixture',
      created_at: 1,
      last_active_at: 1,
      expires_at: Math.floor(Date.now() / 1000) + 1000,
    },
  })
}

function Consumer(props: { onResolved: (key: string | null) => void }) {
  const keys = useApiKeys()
  return (
    <>
      <button
        type='button'
        onClick={() => keys.rememberCreatedKeys([{ ...token, key: RAW }])}
      >
        Show created key
      </button>
      <button
        type='button'
        onClick={() =>
          keys.rememberCreatedKeys([
            { ...token, key: RAW },
            { ...token, id: 8, name: 'staging', key: `${RAW}-two` },
          ])
        }
      >
        Show created batch
      </button>
      <button type='button' onClick={() => keys.manageSecret(token)}>
        Manage fixture key
      </button>
      <button type='button' onClick={() => void keys.resolveRealKeysBatch([7])}>
        Resolve fixture batch
      </button>
      <button
        type='button'
        onClick={() => keys.previewSecret({ ...token, id: 9 }, 'copy')}
      >
        Preview unrelated row
      </button>
      <button
        type='button'
        onClick={() => void keys.resolveRealKey(7).then(props.onResolved)}
      >
        Reveal fixture key
      </button>
      <button
        type='button'
        onClick={async () => {
          const value = await keys.resolveRealKey(7)
          if (value) keys.setResolvedKey(value)
        }}
      >
        Use fixture key
      </button>
      <output data-testid='remembered-keys'>
        {JSON.stringify(keys.resolvedKeys)}
      </output>
      <output data-testid='exported-key'>{keys.resolvedKey}</output>
    </>
  )
}

function renderProvider() {
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  client.setQueryData(['api-keys', 'metadata'], [token])
  const onResolved = vi.fn<(key: string | null) => void>()
  const view = render(
    <QueryClientProvider client={client}>
      <ApiKeysProvider>
        <ApiKeyCell apiKey={token} />
        <Consumer onResolved={onResolved} />
      </ApiKeysProvider>
    </QueryClientProvider>
  )
  return { ...view, onResolved }
}

function assertNoPersistentPlaintext() {
  const stored = (storage: Storage) =>
    Array.from({ length: storage.length }, (_, index) => {
      const key = storage.key(index)
      return key ? [key, storage.getItem(key)] : []
    })
  const snapshot = JSON.stringify({
    queryCache: client
      ?.getQueryCache()
      .getAll()
      .map((query) => query.state.data),
    localStorage: stored(localStorage),
    sessionStorage: stored(sessionStorage),
    url: window.location.href,
  })
  expect(snapshot).not.toContain(RAW)
  expect(snapshot).not.toContain(LOCAL_PASSWORD)
}

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>((yes) => {
    resolve = yes
  })
  return { resolve, promise }
}

async function verifyWithPassword() {
  const verification = await screen.findByRole('dialog', {
    name: 'Security verification',
  })
  const field = await within(verification).findByLabelText('Password', {
    exact: true,
    selector: 'input',
  })
  fireEvent.change(field, { target: { value: LOGIN_PASSWORD } })
  fireEvent.click(within(verification).getByRole('button', { name: 'Verify' }))
}

async function startRead() {
  fireEvent.click(screen.getByRole('button', { name: 'Reveal fixture key' }))
  const password = await screen.findByLabelText('Local sealing password', {
    exact: true,
  })
  fireEvent.change(password, { target: { value: LOCAL_PASSWORD } })
  fireEvent.click(screen.getByRole('button', { name: 'Unlock saved key' }))
  await verifyWithPassword()
}

beforeEach(() => {
  vi.stubGlobal('crypto', webcrypto)
  requests = []
  token = { ...TOKEN }
  action = 'read'
  signIn()
  vi.spyOn(api, 'get').mockImplementation(async (path) => {
    requests.push({ method: 'GET', path })
    if (path === '/api/token/7') {
      return { data: { success: true, data: { ...token } } }
    }
    if (path === '/api/verify/methods') {
      return {
        data: {
          success: true,
          data: {
            scope: 'token.secret.manage',
            methods: [{ method: 'password', available: true }],
            oauth_providers: [],
            password_encryption_enabled: false,
          },
        },
      }
    }
    throw new Error(`Unexpected GET ${path}`)
  })
  vi.spyOn(api, 'post').mockImplementation(async (path, data, options) => {
    const headers = options?.headers as Record<string, string> | undefined
    requests.push({
      method: 'POST',
      path,
      data,
      proof: headers?.['X-Security-Proof'],
    })
    if (path === '/api/token/7/secret/prepare') {
      const params = options?.params as { action?: string } | undefined
      action = params?.action ?? ''
      return {
        data: {
          success: true,
          data: {
            operation: {
              scope: 'token.secret.manage',
              context: {
                token_id: 7,
                action,
                credential_version: 3,
                digest: 'a'.repeat(64),
              },
            },
            ...(token.has_sealed_secret ? { required_method: 'password' } : {}),
          },
        },
      }
    }
    if (path === '/api/verify') {
      return {
        data: {
          success: true,
          data: {
            method: 'password',
            scope: 'token.secret.manage',
            proof_token: 'fixture-security-proof',
            expires_at: Math.floor(Date.now() / 1000) + 300,
          },
        },
      }
    }
    if (path === '/api/token/7/secret/read') {
      return { data: { success: true, data: ENVELOPE } }
    }
    if (path === '/api/token/7/key') {
      return { data: { success: true, data: { key: RAW.slice(3) } } }
    }
    if (path === '/api/token/7/prepare-rotate') {
      return { data: { success: true, data: { state: { required: false } } } }
    }
    if (path === '/api/token/7/rotate') {
      return {
        data: { success: true, data: { ...token, key: `${RAW}-next` } },
      }
    }
    throw new Error(`Unexpected POST ${path}`)
  })
  vi.spyOn(api, 'put').mockImplementation(async (path, data, options) => {
    const headers = options?.headers as Record<string, string> | undefined
    requests.push({
      method: 'PUT',
      path,
      data,
      proof: headers?.['X-Security-Proof'],
    })
    if (path === '/api/token/7/secret') {
      return { data: { success: true, data: null } }
    }
    throw new Error(`Unexpected PUT ${path}`)
  })
})

afterEach(() => {
  cleanup()
  client?.clear()
  client = undefined
  useAuthStore.getState().auth.reset()
  vi.useRealTimers()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

describe('API key secret Provider and security dialog lifecycle', () => {
  test('an unrelated row cannot interrupt batch metadata loading', async () => {
    const gate = deferred<void>()
    vi.mocked(api.get).mockImplementationOnce(async () => {
      await gate.promise
      return { data: { success: true, data: token } }
    })
    renderProvider()
    fireEvent.click(
      screen.getByRole('button', { name: 'Resolve fixture batch' })
    )
    fireEvent.click(
      screen.getByRole('button', { name: 'Preview unrelated row' })
    )
    fireEvent.click(screen.getByRole('button', { name: 'Manage fixture key' }))
    expect(api.get).toHaveBeenCalledTimes(1)
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    await act(async () => {
      gate.resolve()
    })
    expect(
      await screen.findByLabelText('Local sealing password', { exact: true })
    ).toBeVisible()
    fireEvent.click(screen.getByRole('button', { name: 'Close' }))
    await waitFor(() =>
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    )
    fireEvent.click(screen.getByRole('button', { name: 'Manage fixture key' }))
    expect(await screen.findByRole('dialog')).toBeVisible()
  })

  test('closing the save form in a batch returns to the other key without extending the original display window', async () => {
    token = { ...token, has_sealed_secret: false }
    vi.useFakeTimers()
    renderProvider()
    fireEvent.click(screen.getByRole('button', { name: 'Show created batch' }))
    await act(async () => {
      await vi.advanceTimersByTimeAsync(80_000)
    })
    fireEvent.click(
      screen.getAllByRole('button', { name: 'Save for later' })[0]
    )
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1)
    })
    const form = within(screen.getByRole('dialog', { name: 'Save for later' }))
    fireEvent.click(form.getByRole('button', { name: 'Close' }))
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1)
    })
    expect(screen.getByDisplayValue(`${RAW}-two`)).toBeVisible()
    await act(async () => {
      await vi.advanceTimersByTimeAsync(9_998)
    })
    expect(screen.queryByDisplayValue(`${RAW}-two`)).not.toBeInTheDocument()
    assertNoPersistentPlaintext()
  })

  test('copy after creation shows the full key and supports retry when the clipboard is unavailable', async () => {
    token = { ...token, has_sealed_secret: false }
    const write = vi
      .fn()
      .mockRejectedValueOnce(new Error('clipboard denied'))
      .mockResolvedValue(undefined)
    vi.stubGlobal(
      'navigator',
      Object.assign(Object.create(window.navigator), {
        clipboard: { writeText: write },
      })
    )
    renderProvider()
    fireEvent.click(screen.getByRole('button', { name: 'Show created key' }))
    const created = within(
      screen.getByRole('dialog', { name: 'Save your API keys' })
    )
    expect(
      created.getByRole('button', { name: 'Save for later' })
    ).toBeVisible()
    fireEvent.click(created.getByRole('button', { name: 'Close' }))
    await waitFor(() =>
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    )
    fireEvent.click(screen.getByRole('button', { name: 'Copy API key' }))
    const dialog = within(
      await screen.findByRole('dialog', { name: 'Copy API key' })
    )
    const field = dialog.getByRole('textbox', { name: 'Full API Key' })
    expect(field).toHaveValue(RAW)
    expect(field).toHaveAttribute('readonly')
    expect(await dialog.findByRole('alert')).toHaveTextContent(
      'Copy failed. Select the key and copy it manually.'
    )
    expect(fireEvent.mouseDown(field, { button: 0 })).toBe(false)
    fireEvent.click(field)
    expect(field).toHaveProperty('selectionStart', 0)
    expect(field).toHaveProperty('selectionEnd', RAW.length)
    expect(fireEvent.mouseDown(field, { button: 2 })).toBe(true)
    fireEvent.click(dialog.getByRole('button', { name: 'Copy API key' }))
    expect(await dialog.findByRole('button', { name: 'Copied' })).toBeVisible()
    expect(write).toHaveBeenLastCalledWith(RAW)
    expect(requests).toEqual([])
    assertNoPersistentPlaintext()
  })

  test('a late failed clipboard write cannot replace newer success feedback', async () => {
    const gate = deferred<void>()
    const write = vi
      .fn()
      .mockImplementationOnce(async () => {
        await gate.promise
        throw new Error('stale clipboard failure')
      })
      .mockResolvedValue(undefined)
    vi.stubGlobal(
      'navigator',
      Object.assign(Object.create(window.navigator), {
        clipboard: { writeText: write },
      })
    )
    renderProvider()
    fireEvent.click(screen.getByRole('button', { name: 'Show created key' }))
    const dialog = within(screen.getByRole('dialog'))
    const button = dialog.getByRole('button', { name: 'Copy API key' })
    fireEvent.click(button)
    fireEvent.click(button)
    await dialog.findByRole('button', { name: 'Copied' })
    await act(async () => gate.resolve())
    expect(dialog.queryByRole('alert')).toBeNull()
    expect(button).toHaveTextContent('Copied')
  })

  test('an uncached preview uses the newly saved encrypted copy even when the list is stale', async () => {
    token = { ...TOKEN, has_sealed_secret: false }
    renderProvider()
    token = { ...TOKEN }
    fireEvent.click(screen.getByRole('button', { name: 'Copy API key' }))
    expect(await screen.findByLabelText('Local sealing password')).toBeVisible()
    expect(screen.queryByRole('button', { name: 'Rotate key' })).toBeNull()
    expect(requests).toEqual([{ method: 'GET', path: '/api/token/7' }])
  })

  test('rotation clears the old copy feedback until the replacement is copied', async () => {
    token = { ...TOKEN, has_sealed_secret: false }
    const write = vi.fn().mockResolvedValue(undefined)
    vi.stubGlobal(
      'navigator',
      Object.assign(Object.create(window.navigator), {
        clipboard: { writeText: write },
      })
    )
    renderProvider()
    fireEvent.click(screen.getByRole('button', { name: 'Show created key' }))
    const created = within(screen.getByRole('dialog'))
    fireEvent.click(created.getByRole('button', { name: 'Copy API key' }))
    await created.findByRole('button', { name: 'Copied' })
    fireEvent.click(created.getByRole('button', { name: 'Close' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    fireEvent.click(screen.getByRole('button', { name: 'Manage fixture key' }))
    fireEvent.click(screen.getByRole('button', { name: 'Rotate key' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Continue' }))
    await screen.findByDisplayValue(`${RAW}-next`)
    const dialog = within(screen.getByRole('dialog', { name: 'Key security' }))
    expect(dialog.queryByRole('button', { name: 'Copied' })).toBeNull()
    expect(write).toHaveBeenCalledExactlyOnceWith(RAW)
    fireEvent.click(dialog.getByRole('button', { name: 'Copy API key' }))
    expect(await dialog.findByRole('button', { name: 'Copied' })).toBeVisible()
    expect(write).toHaveBeenLastCalledWith(`${RAW}-next`)
  })

  test('copying a sealed key reveals the verified plaintext with a working copy action, never a security management dialog', async () => {
    const write = vi.fn().mockResolvedValue(undefined)
    vi.stubGlobal(
      'navigator',
      Object.assign(Object.create(window.navigator), {
        clipboard: { writeText: write },
      })
    )
    renderProvider()
    fireEvent.click(screen.getByRole('button', { name: 'Copy API key' }))
    const dialog = within(
      await screen.findByRole('dialog', { name: 'Copy API key' })
    )
    expect(write).not.toHaveBeenCalled()
    fireEvent.change(dialog.getByLabelText('Local sealing password'), {
      target: { value: LOCAL_PASSWORD },
    })
    fireEvent.click(dialog.getByRole('button', { name: 'Unlock saved key' }))
    await verifyWithPassword()
    expect(
      await dialog.findByRole('textbox', { name: 'Full API Key' })
    ).toHaveValue(RAW)
    expect(write).toHaveBeenCalledWith(RAW)
    expect(
      dialog.queryByRole('button', { name: 'Rotate key' })
    ).not.toBeInTheDocument()
    expect(
      dialog.queryByRole('button', { name: 'Remove encrypted copy' })
    ).not.toBeInTheDocument()
    assertNoPersistentPlaintext()
  })

  test('legacy claim follows prepare, real security verification UI, and the proof-bound actual request', async () => {
    token = { ...token, has_sealed_secret: false, legacy_key_available: true }
    const view = renderProvider()
    fireEvent.click(screen.getByRole('button', { name: 'Reveal fixture key' }))
    fireEvent.click(
      await screen.findByRole('button', { name: 'Claim existing key once' })
    )

    await verifyWithPassword()

    await waitFor(() => expect(view.onResolved).toHaveBeenCalledWith(RAW))
    expect(screen.getByTestId('remembered-keys')).toHaveTextContent(RAW)
    expect(
      requests.map((request) => `${request.method} ${request.path}`)
    ).toEqual([
      'GET /api/token/7',
      'POST /api/token/7/secret/prepare',
      'GET /api/verify/methods',
      'POST /api/verify',
      'POST /api/token/7/key',
    ])
    expect(requests.at(-1)).toMatchObject({
      data: '{}',
      proof: 'fixture-security-proof',
    })
    expect(
      requests.find((request) => request.path === '/api/verify')?.data
    ).toMatchObject({
      method: 'password',
      password: LOGIN_PASSWORD,
      scope: 'token.secret.manage',
      context: { action: 'claim', token_id: 7, credential_version: 3 },
    })
    assertNoPersistentPlaintext()
  })

  test('read obtains only the envelope and decrypts locally without uploading the sealing password or key', async () => {
    const view = renderProvider()

    await startRead()

    await waitFor(() => expect(view.onResolved).toHaveBeenCalledWith(RAW))
    const actual = requests.find(
      (request) => request.path === '/api/token/7/secret/read'
    )
    expect(actual).toMatchObject({
      data: '{}',
      proof: 'fixture-security-proof',
    })
    expect(JSON.stringify(requests)).not.toContain(RAW)
    expect(JSON.stringify(requests)).not.toContain(LOCAL_PASSWORD)
    assertNoPersistentPlaintext()
  })

  test('saving an encrypted copy uploads only a locally generated envelope after real verification', async () => {
    const view = renderProvider()
    await startRead()
    await waitFor(() => expect(view.onResolved).toHaveBeenCalledWith(RAW))
    fireEvent.click(screen.getByRole('button', { name: 'Manage fixture key' }))
    fireEvent.change(
      await screen.findByLabelText('Local sealing password', {
        exact: true,
        selector: 'input',
      }),
      { target: { value: LOCAL_PASSWORD } }
    )
    fireEvent.change(
      screen.getByLabelText('Confirm sealing password', { selector: 'input' }),
      { target: { value: LOCAL_PASSWORD } }
    )
    fireEvent.click(screen.getByRole('button', { name: 'Save encrypted key' }))

    await verifyWithPassword()

    await waitFor(() =>
      expect(requests.some((request) => request.method === 'PUT')).toBe(true)
    )
    const uploaded = requests.find((request) => request.method === 'PUT')
    expect(uploaded).toMatchObject({
      path: '/api/token/7/secret',
      proof: 'fixture-security-proof',
    })
    const envelope = JSON.parse(String(uploaded?.data)) as TokenSecretEnvelope
    expect(Object.keys(envelope).sort()).toEqual(['kdf', 'sealed', 'version'])
    await expect(openKey(envelope, LOCAL_PASSWORD)).resolves.toBe(RAW)
    expect(
      [...requests]
        .reverse()
        .find((request) => request.path === '/api/token/7/secret/prepare')?.data
    ).toBe(uploaded?.data)
    expect(JSON.stringify(requests)).not.toContain(RAW)
    expect(JSON.stringify(requests)).not.toContain(LOCAL_PASSWORD)
    assertNoPersistentPlaintext()
  })

  test.each(['unmount', 'account', 'session', 'tenant'] as const)(
    'late real decrypt after %s publishes no plaintext',
    async (change) => {
      const gate = deferred<void>()
      const original = webcrypto.subtle.decrypt.bind(webcrypto.subtle)
      let pending: Promise<ArrayBuffer> | undefined
      const decrypt = vi
        .spyOn(webcrypto.subtle, 'decrypt')
        .mockImplementation((...args) => {
          pending = (async () => {
            const result = await original(...args)
            await gate.promise
            return result
          })()
          return pending
        })
      const view = renderProvider()
      await startRead()
      await waitFor(() => expect(decrypt).toHaveBeenCalledTimes(1))

      if (change === 'unmount') view.unmount()
      else {
        act(() => {
          signIn(
            change === 'account' ? 2 : 1,
            change === 'tenant' ? 'fixture-session' : 'next-session',
            change === 'tenant' ? 7 : 0
          )
        })
      }
      await act(async () => {
        gate.resolve()
        await pending
        await Promise.resolve()
      })

      expect(view.onResolved).not.toHaveBeenCalledWith(RAW)
      if (change !== 'unmount') {
        expect(screen.getByTestId('remembered-keys')).not.toHaveTextContent(RAW)
      }
      assertNoPersistentPlaintext()
    }
  )

  test.each(['account', 'session', 'tenant'] as const)(
    '%s switches clear cached plaintext and close the creation dialog',
    async (change) => {
      renderProvider()
      fireEvent.click(screen.getByRole('button', { name: 'Show created key' }))
      expect(screen.getByRole('textbox', { name: 'Full API Key' })).toHaveValue(
        RAW
      )

      act(() => {
        signIn(
          change === 'account' ? 2 : 1,
          change === 'tenant' ? 'fixture-session' : 'next-session',
          change === 'tenant' ? 7 : 0
        )
      })

      await waitFor(() =>
        expect(
          screen.queryByRole('textbox', { name: 'Full API Key' })
        ).not.toBeInTheDocument()
      )
      expect(screen.getByTestId('remembered-keys')).not.toHaveTextContent(RAW)
      expect(screen.getByTestId('exported-key')).toBeEmptyDOMElement()
      assertNoPersistentPlaintext()
    }
  )

  test('closing the one-time creation display leaves no plaintext in persistent storage or query cache', async () => {
    renderProvider()
    fireEvent.click(screen.getByRole('button', { name: 'Show created key' }))
    expect(screen.getByRole('textbox', { name: 'Full API Key' })).toHaveValue(
      RAW
    )
    const display = screen.getByRole('dialog', { name: 'Save your API keys' })

    fireEvent.click(within(display).getByRole('button', { name: 'Close' }))

    await waitFor(() =>
      expect(
        screen.queryByRole('textbox', { name: 'Full API Key' })
      ).not.toBeInTheDocument()
    )
    assertNoPersistentPlaintext()
    expect(requests).toEqual([])
  })

  test('created plaintext and exported copies expire after 90 seconds without extending on reuse', async () => {
    vi.useFakeTimers()
    renderProvider()
    fireEvent.click(screen.getByRole('button', { name: 'Show created key' }))
    fireEvent.click(
      within(
        screen.getByRole('dialog', { name: 'Save your API keys' })
      ).getByRole('button', { name: 'Close' })
    )
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1)
    })
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Use fixture key' }))
    })
    expect(screen.getByTestId('exported-key')).toHaveTextContent(RAW)
    await act(async () => {
      await vi.advanceTimersByTimeAsync(89998)
    })
    expect(screen.getByTestId('remembered-keys')).toHaveTextContent(RAW)

    await act(async () => {
      await vi.advanceTimersByTimeAsync(1)
    })

    expect(screen.getByTestId('remembered-keys')).not.toHaveTextContent(RAW)
    expect(screen.getByTestId('exported-key')).toBeEmptyDOMElement()
    expect(requests).toEqual([])
    assertNoPersistentPlaintext()
  })

  test('the save-for-later dialog also closes and releases displayed plaintext after 90 seconds', async () => {
    vi.useFakeTimers()
    renderProvider()
    fireEvent.click(screen.getByRole('button', { name: 'Show created key' }))
    fireEvent.click(
      within(
        screen.getByRole('dialog', { name: 'Save your API keys' })
      ).getByRole('button', { name: 'Save for later' })
    )
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1)
    })
    expect(screen.getByRole('textbox', { name: 'Full API Key' })).toHaveValue(
      RAW
    )

    await act(async () => {
      await vi.advanceTimersByTimeAsync(90000)
    })

    expect(
      screen.queryByRole('dialog', { name: 'Save for later' })
    ).not.toBeInTheDocument()
    expect(screen.getByTestId('remembered-keys')).not.toHaveTextContent(RAW)
    assertNoPersistentPlaintext()
  })

  test('reopening key security keeps the original plaintext expiry', async () => {
    vi.useFakeTimers()
    renderProvider()
    fireEvent.click(screen.getByRole('button', { name: 'Show created key' }))
    fireEvent.click(
      within(
        screen.getByRole('dialog', { name: 'Save your API keys' })
      ).getByRole('button', { name: 'Close' })
    )
    await act(async () => {
      await vi.advanceTimersByTimeAsync(80_000)
    })
    fireEvent.click(screen.getByRole('button', { name: 'Manage fixture key' }))
    expect(screen.getByRole('textbox', { name: 'Full API Key' })).toHaveValue(
      RAW
    )

    await act(async () => {
      await vi.advanceTimersByTimeAsync(10_000)
    })

    expect(
      screen.queryByRole('dialog', { name: 'Key security' })
    ).not.toBeInTheDocument()
    expect(screen.getByTestId('remembered-keys')).not.toHaveTextContent(RAW)
    assertNoPersistentPlaintext()
  })

  test('a hash-only key offers rotation and sends no legacy plaintext request', async () => {
    token = { ...token, has_sealed_secret: false, legacy_key_available: false }
    renderProvider()
    fireEvent.click(screen.getByRole('button', { name: 'Reveal fixture key' }))

    expect(
      await screen.findByText(
        'Only the key hash is stored. Use your saved copy or rotate this key to get a new secret.'
      )
    ).toBeVisible()
    expect(screen.getByRole('button', { name: 'Rotate key' })).toBeVisible()
    expect(
      screen.queryByRole('button', { name: 'Claim existing key once' })
    ).not.toBeInTheDocument()
    expect(requests.map((request) => request.path)).toEqual(['/api/token/7'])
    assertNoPersistentPlaintext()
  })
})
