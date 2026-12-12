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
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { apiKeySchema } from '@/features/keys/types'
import { api } from '@/lib/api'
import { STATUS_QUERY_KEY } from '@/lib/status-query'
import { useAuthStore } from '@/stores/auth-store'

import { ConnectAgentGuide } from '../components/agent-guide'
import { CONNECT_AGENTS } from '../lib/agents'

const RAW = 'guide-fixture-0123456789abcdef'
const token = apiKeySchema.parse({
  id: 7,
  name: 'Guide key',
  key: '****cdef',
  status: 1,
  remain_quota: 0,
  used_quota: 0,
  unlimited_quota: true,
  expired_time: -1,
  created_time: 1,
  accessed_time: 0,
  model_limits_enabled: false,
  legacy_key_available: true,
  credential_version: 1,
})
const i18n = createInstance()
await i18n.init({
  lng: 'en',
  resources: { en: { translation: {} } },
  initAsync: false,
})
let client: QueryClient | undefined
let preview: string[] | null
let keys: (typeof token)[]

function signIn(id = 1, subsiteID = 0) {
  useAuthStore.getState().auth.setBundle({
    user: { id, username: `fixture-${id}`, role: 1, subsite_id: subsiteID },
    access_token: 'fixture-access',
    token_type: 'Bearer',
    access_expires_at: 4_000_000_000,
    session: {
      sid: `fixture-session-${id}`,
      current: true,
      login_method: 'password',
      ip: '192.0.2.1',
      user_agent: 'fixture',
      created_at: 1,
      last_active_at: 1,
      expires_at: 4_000_000_000,
    },
  })
}

beforeEach(() => {
  signIn()
  keys = [token]
  preview = ['gpt-allowed', 'text-embedding-v3', 'invalid\nmodel']
  vi.spyOn(api, 'get').mockImplementation(async (path) => {
    if (path === '/api/token/7?view=models') {
      if (preview === null) throw new Error('preview failed')
      return { data: { success: true, data: preview } }
    }
    if (path === '/api/token/8?view=models') {
      return { data: { success: true, data: ['gpt-second'] } }
    }
    if (path.startsWith('/api/token/?')) {
      return {
        data: { success: true, data: { items: keys, total: keys.length } },
      }
    }
    if (path === '/api/token/7') return { data: { success: true, data: token } }
    if (path === '/api/verify/methods') {
      return {
        data: {
          success: true,
          data: {
            methods: [{ method: 'password', available: true }],
            oauth_providers: [],
            password_encryption_enabled: false,
          },
        },
      }
    }
    return { data: { success: true, data: {} } }
  })
  vi.spyOn(api, 'post').mockImplementation(async (path) => {
    if (path.endsWith('/secret/prepare')) {
      return {
        data: {
          success: true,
          data: {
            operation: {
              scope: 'token.secret.manage',
              context: {
                token_id: 7,
                action: 'claim',
                credential_version: 1,
                digest: 'a'.repeat(64),
              },
            },
          },
        },
      }
    }
    if (path === '/api/verify') {
      return {
        data: {
          success: true,
          data: {
            proof_token: 'fixture-proof',
            scope: 'token.secret.manage',
            method: 'password',
            expires_at: 4_000_000_000,
          },
        },
      }
    }
    if (path.endsWith('/key')) {
      return { data: { success: true, data: { key: RAW } } }
    }
    throw new Error('Unexpected credential request')
  })
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => ({
      ok: true,
      json: async () => ({ data: [{ id: 'gpt-fixture' }] }),
    }))
  )
})

afterEach(() => {
  cleanup()
  client?.clear()
  client = undefined
  useAuthStore.getState().auth.reset()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  vi.useRealTimers()
  localStorage.clear()
  sessionStorage.clear()
})

function renderGuide() {
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  client.setQueryData(STATUS_QUERY_KEY, { system_name: 'Fixture' })
  return render(
    <QueryClientProvider client={client}>
      <I18nextProvider i18n={i18n}>
        <ConnectAgentGuide agent={CONNECT_AGENTS[0]} keysOnly />
      </I18nextProvider>
    </QueryClientProvider>
  )
}

async function unlock() {
  fireEvent.click(
    await screen.findByRole('button', { name: 'Unlock selected key' })
  )
  fireEvent.click(
    await screen.findByRole('button', { name: 'Claim existing key once' })
  )
  const dialog = within(
    await screen.findByRole('dialog', { name: 'Security verification' })
  )
  fireEvent.change(
    await dialog.findByLabelText('Password', { selector: 'input' }),
    { target: { value: 'fixture-password' } }
  )
  fireEvent.click(dialog.getByRole('button', { name: 'Verify' }))
  await screen.findByRole('button', { name: 'Copy API key' })
}

test('lists only eligible text models for a locked key without reading its secret', async () => {
  renderGuide()
  const picker = await screen.findByRole('combobox', { name: 'Model' })
  await waitFor(() => expect(picker).toHaveValue('gpt-allowed'))
  await userEvent.setup().click(picker)
  expect(
    await screen.findByRole('option', { name: 'gpt-allowed' })
  ).toBeVisible()
  expect(screen.getAllByRole('option')).toHaveLength(1)
  expect(api.post).not.toHaveBeenCalled()
  expect(fetch).not.toHaveBeenCalled()
})

test('switching locked keys replaces the model list without requesting a credential', async () => {
  keys.push({ ...token, id: 8, name: 'Second key' })
  const user = userEvent.setup()
  renderGuide()
  const picker = await screen.findByRole('combobox', { name: 'Model' })
  await waitFor(() => expect(picker).toHaveValue('gpt-allowed'))
  await user.click(screen.getByRole('combobox', { name: 'API key' }))
  await user.click(await screen.findByRole('option', { name: 'Second key' }))
  await waitFor(() => expect(picker).toHaveValue('gpt-second'))
  expect(api.post).not.toHaveBeenCalled()
  expect(fetch).not.toHaveBeenCalled()
})

test('shows a genuine empty catalog separately from a loading failure', async () => {
  preview = []
  renderGuide()
  expect(
    await screen.findByPlaceholderText('No models available')
  ).toBeDisabled()
  expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull()
})

test('can retry a failed preview without unlocking', async () => {
  preview = null
  renderGuide()
  expect(
    await screen.findByPlaceholderText('Failed to load models')
  ).toBeDisabled()
  preview = ['gpt-retry']
  fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
  await waitFor(() =>
    expect(screen.getByRole('combobox', { name: 'Model' })).toHaveValue(
      'gpt-retry'
    )
  )
  expect(api.post).not.toHaveBeenCalled()
  expect(fetch).not.toHaveBeenCalled()
})

test('loads only masked metadata until the user explicitly unlocks the selected key', async () => {
  renderGuide()
  expect(
    await screen.findByRole('button', { name: 'Unlock selected key' })
  ).toBeEnabled()
  expect(api.post).not.toHaveBeenCalled()
  expect(fetch).not.toHaveBeenCalled()
  expect(
    screen.getByRole('button', { name: 'Show key in snippets' })
  ).toBeDisabled()
})

test('preserves guide model discovery and copying after the complete verified claim flow', async () => {
  renderGuide()
  await unlock()
  await waitFor(() =>
    expect(fetch).toHaveBeenCalledWith(
      expect.any(URL),
      expect.objectContaining({
        headers: { Authorization: `Bearer sk-${RAW}` },
      })
    )
  )
  expect(api.post).toHaveBeenCalledWith(
    '/api/token/7/key',
    '{}',
    expect.objectContaining({
      headers: expect.objectContaining({ 'X-Security-Proof': 'fixture-proof' }),
      singleUseAuthorization: true,
    })
  )
  expect(
    screen.getByRole('button', { name: 'Show key in snippets' })
  ).toBeEnabled()
  expect(
    JSON.stringify(
      client
        ?.getQueryCache()
        .getAll()
        .map((query) => ({ key: query.queryKey, data: query.state.data }))
    )
  ).not.toContain(RAW)
  expect(window.location.href).not.toContain(RAW)
})

test('clears the unlocked guide key when the account changes', async () => {
  renderGuide()
  await unlock()
  act(() => signIn(2))
  await waitFor(() =>
    expect(screen.queryByRole('button', { name: 'Copy API key' })).toBeNull()
  )
  expect(
    await screen.findByRole('button', { name: 'Unlock selected key' })
  ).toBeEnabled()
})

test('a same-account tenant switch retires unlocked guide plaintext', async () => {
  renderGuide()
  await unlock()
  act(() => signIn(1, 7))
  await waitFor(() =>
    expect(screen.queryByRole('button', { name: 'Copy API key' })).toBeNull()
  )
  expect(
    await screen.findByRole('button', { name: 'Unlock selected key' })
  ).toBeEnabled()
  expect(
    JSON.stringify(
      client
        ?.getQueryCache()
        .getAll()
        .map((query) => ({ key: query.queryKey, data: query.state.data }))
    )
  ).not.toContain(RAW)
})
