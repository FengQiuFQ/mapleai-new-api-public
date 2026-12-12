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

import { TooltipProvider } from '@/components/ui/tooltip'
import * as chatLinks from '@/features/chat/lib/chat-links'
import { apiKeySchema } from '@/features/keys/types'
import { api } from '@/lib/api'
import * as clipboard from '@/lib/copy-to-clipboard'
import { STATUS_QUERY_KEY } from '@/lib/status-query'
import { useAuthStore } from '@/stores/auth-store'

import { ConnectAgentGuide } from '../components/agent-guide'
import * as agents from '../lib/agents'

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
let previewPending: Promise<void> | undefined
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
  previewPending = undefined
  preview = ['gpt-allowed', 'text-embedding-v3', 'invalid\nmodel']
  vi.spyOn(api, 'get').mockImplementation(async (path) => {
    if (path === '/api/token/7?view=models') {
      await previewPending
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

function renderGuide(full = false, agentId = 'codex') {
  const agent = agents.findConnectAgent(agentId)
  if (!agent) throw new Error(`Missing test agent ${agentId}`)
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  client.setQueryData(STATUS_QUERY_KEY, { system_name: 'Fixture' })
  return render(
    <QueryClientProvider client={client}>
      <I18nextProvider i18n={i18n}>
        <TooltipProvider>
          <ConnectAgentGuide agent={agent} publicView keysOnly={!full} />
        </TooltipProvider>
      </I18nextProvider>
    </QueryClientProvider>
  )
}

async function verifyClaim() {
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
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
}

async function showKey() {
  await loadedModel()
  fireEvent.click(
    await screen.findByRole('button', { name: 'Show key in snippets' })
  )
  await verifyClaim()
  await screen.findByText(`sk-${RAW}`)
}

async function loadedModel() {
  const picker = await screen.findByRole('combobox', { name: 'Model' })
  await waitFor(() => expect(picker).toHaveValue('gpt-allowed'))
  return picker
}

test('lists only eligible text models without a separate unlock action or reading a secret', async () => {
  renderGuide()
  const picker = await screen.findByRole('combobox', { name: 'Model' })
  await waitFor(() => expect(picker).toHaveValue('gpt-allowed'))
  expect(screen.queryByText('Unlock selected key')).toBeNull()
  expect(screen.queryByRole('dialog')).toBeNull()
  expect(
    screen.getByRole('button', { name: 'Show key in snippets' })
  ).toBeEnabled()
  await userEvent.setup().click(picker)
  expect(
    await screen.findByRole('option', { name: 'gpt-allowed' })
  ).toBeVisible()
  expect(screen.getAllByRole('option')).toHaveLength(1)
  expect(api.post).not.toHaveBeenCalled()
  expect(fetch).not.toHaveBeenCalled()
})

test('switching keys replaces the model list without requesting a credential', async () => {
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

test('keeps the picker disabled while a cancellable preview loads and supports scoped model names', async () => {
  let finishPreview!: () => void
  previewPending = new Promise<void>((resolve) => {
    finishPreview = resolve
  })
  preview = [
    '@org/text-model',
    '@org/text-model',
    'bad model',
    'bad\u0000model',
    'bad\nmodel',
    'bad-model\n',
    '模'.repeat(86),
    '',
  ]
  renderGuide()
  expect(await screen.findByPlaceholderText('Loading...')).toBeDisabled()
  expect(api.get).toHaveBeenCalledWith(
    '/api/token/7?view=models',
    expect.objectContaining({
      disableDuplicate: true,
      signal: expect.any(AbortSignal),
    })
  )
  finishPreview()
  const picker = screen.getByRole('combobox', { name: 'Model' })
  await waitFor(() => expect(picker).toHaveValue('@org/text-model'))
  expect(picker).toBeEnabled()
  await userEvent.setup().click(picker)
  expect(await screen.findAllByRole('option')).toHaveLength(1)
  expect(api.post).not.toHaveBeenCalled()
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

test('copies Codex config without a credential, then requests it only for auth.json', async () => {
  const copy = vi.spyOn(clipboard, 'copyToClipboard').mockResolvedValue(true)
  renderGuide(true)
  await loadedModel()
  expect(screen.queryByText('Unlock selected key')).toBeNull()
  expect(
    screen.getByRole('button', { name: 'Import to CC Switch' })
  ).toBeEnabled()
  fireEvent.click(screen.getAllByRole('button', { name: 'Copy code' })[1])
  await waitFor(() =>
    expect(copy).toHaveBeenCalledWith(expect.stringContaining('gpt-allowed'))
  )
  expect(api.post).not.toHaveBeenCalled()
  expect(api.get).not.toHaveBeenCalledWith('/api/token/7')
  await userEvent
    .setup()
    .click(screen.getByRole('tab', { name: '~/.codex/auth.json' }))
  fireEvent.click(screen.getAllByRole('button', { name: 'Copy code' })[1])
  await verifyClaim()
  await waitFor(() =>
    expect(copy).toHaveBeenLastCalledWith(
      JSON.stringify({ OPENAI_API_KEY: `sk-${RAW}` }, null, 2)
    )
  )
  expect(copy).toHaveBeenCalledTimes(2)
  expect(document.body.textContent).not.toContain(RAW)
  expect(document.querySelector('a[href^="ccswitch:"]')).toBeNull()
  expect(fetch).not.toHaveBeenCalled()
})

test('cancelled credential actions do not copy placeholders or start an import', async () => {
  const buildLink = vi.spyOn(agents, 'buildCcSwitchImportUrl')
  const copy = vi.spyOn(clipboard, 'copyToClipboard').mockResolvedValue(true)
  const user = userEvent.setup()
  renderGuide(true)
  await loadedModel()
  await user.click(screen.getByRole('tab', { name: '~/.codex/auth.json' }))
  for (const action of [
    screen.getAllByRole('button', { name: 'Copy code' })[1],
    screen.getByRole('button', { name: 'Import to CC Switch' }),
  ]) {
    await user.click(action)
    await screen.findByRole('button', { name: 'Claim existing key once' })
    await user.keyboard('{Escape}')
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  }
  expect(copy).not.toHaveBeenCalled()
  expect(buildLink).not.toHaveBeenCalled()
  expect(api.post).not.toHaveBeenCalled()
  expect(fetch).not.toHaveBeenCalled()
  expect(screen.getByRole('combobox', { name: 'Model' })).toHaveValue(
    'gpt-allowed'
  )
})

test.each([
  ['codex', 'Import to CC Switch'],
  ['cherry-studio', 'Import to Cherry Studio'],
])(
  'builds a %s import only after the user requests it and verifies',
  async (id, label) => {
    const cc = vi
      .spyOn(agents, 'buildCcSwitchImportUrl')
      .mockReturnValue('#cc-test')
    const cherry = vi
      .spyOn(chatLinks, 'resolveChatUrl')
      .mockReturnValue('#cherry-test')
    renderGuide(true, id)
    await loadedModel()
    fireEvent.click(screen.getByRole('button', { name: label }))
    expect(cc).not.toHaveBeenCalled()
    expect(cherry).not.toHaveBeenCalled()
    await verifyClaim()
    if (id === 'codex') {
      expect(cc).toHaveBeenCalledWith(
        'codex',
        expect.objectContaining({ apiKey: `sk-${RAW}`, model: 'gpt-allowed' })
      )
      expect(cherry).not.toHaveBeenCalled()
    } else {
      expect(cherry).toHaveBeenCalledWith(
        expect.objectContaining({ apiKey: `sk-${RAW}` })
      )
      expect(cc).not.toHaveBeenCalled()
    }
    expect(document.body.innerHTML).not.toContain(RAW)
    expect(fetch).not.toHaveBeenCalled()
  }
)

test('switching away and back leaves the previous key masked', async () => {
  keys.push({ ...token, id: 8, name: 'Second key' })
  const user = userEvent.setup()
  renderGuide()
  await showKey()
  for (const keyName of ['Second key', 'Guide key']) {
    await user.click(screen.getByRole('combobox', { name: 'API key' }))
    await user.click(await screen.findByRole('option', { name: keyName }))
    expect(document.body.textContent).not.toContain(RAW)
    expect(
      screen.getByRole('button', { name: 'Show key in snippets' })
    ).toBeEnabled()
  }
  await loadedModel()
  expect(api.post).toHaveBeenCalledTimes(3)
  expect(fetch).not.toHaveBeenCalled()
})

test('explicit reveal retains the selected model and never uses plaintext for discovery', async () => {
  preview = ['gpt-allowed', 'gpt-other']
  renderGuide()
  const user = userEvent.setup()
  await user.click(await loadedModel())
  await user.click(await screen.findByRole('option', { name: 'gpt-other' }))
  fireEvent.click(screen.getByRole('button', { name: 'Show key in snippets' }))
  await verifyClaim()
  await screen.findByText(`sk-${RAW}`)
  expect(screen.getByRole('combobox', { name: 'Model' })).toHaveValue(
    'gpt-other'
  )
  expect(fetch).not.toHaveBeenCalled()
  expect(api.post).toHaveBeenCalledWith(
    '/api/token/7/key',
    '{}',
    expect.objectContaining({
      headers: expect.objectContaining({ 'X-Security-Proof': 'fixture-proof' }),
      singleUseAuthorization: true,
    })
  )
  expect(screen.getByRole('button', { name: 'Copy API key' })).toBeEnabled()
  fireEvent.click(screen.getByRole('button', { name: 'Hide key in snippets' }))
  expect(document.body.textContent).not.toContain(RAW)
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

test('clears the displayed guide key when the account changes', async () => {
  renderGuide()
  await showKey()
  act(() => signIn(2))
  await waitFor(() =>
    expect(screen.queryByRole('button', { name: 'Copy API key' })).toBeNull()
  )
  expect(
    await screen.findByRole('button', { name: 'Show key in snippets' })
  ).toBeEnabled()
})

test('a same-account tenant switch retires guide plaintext', async () => {
  renderGuide()
  await showKey()
  act(() => signIn(1, 7))
  await waitFor(() =>
    expect(screen.queryByRole('button', { name: 'Copy API key' })).toBeNull()
  )
  expect(
    await screen.findByRole('button', { name: 'Show key in snippets' })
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
