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
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { SelfOperatedChannelsSection } from '.'
import { SELF_OPERATED_CHANNEL_PATH, type SelfOperatedChannel } from './api'
import { SelfOperatedChannelEditor } from './channel-editor'
import { SelfOperatedChannelTestDialog } from './channel-test-dialog'
import {
  channelForm,
  channelFormError,
  channelFormSchema,
  channelPayload,
  SELF_OPERATED_CONNECTORS,
} from './lib/form'

const transport = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  request: vi.fn(),
}))
const verification = vi.hoisted(() => ({
  cancel: vi.fn(),
  requestVerification: vi.fn(),
}))
vi.mock('@/lib/api', () => ({ api: transport }))
vi.mock('@/features/auth/secure-verification', () => ({
  useSecureVerification: () => ({ ...verification, dialogProps: {} }),
  SecureVerificationDialog: () => null,
}))
vi.mock('@/lib/lobe-icon', () => ({
  getLobeIcon: (name: string) => (
    <span data-testid='provider-icon'>{name}</span>
  ),
}))

const saved: SelfOperatedChannel = {
  id: 9,
  subsite_id: 7,
  name: 'Private channel',
  type: 1,
  base_url: 'https://upstream.example',
  models: 'model-a,model-b',
  group: 's7:ch-9',
  model_mapping: null,
  test_model: 'model-a',
  status: 2,
  weight: 1,
  priority: 0,
  key_configured: true,
  funding_mode: 'balance_only',
}

beforeEach(() => {
  vi.stubGlobal('crypto', webcrypto)
  verification.requestVerification.mockResolvedValue({
    proof_token: 'single-use-proof',
  })
  transport.request.mockResolvedValue({ data: { success: true, data: saved } })
  transport.post.mockResolvedValue({
    data: { success: true, data: ['fresh-model'], time: 0.25 },
  })
  transport.get.mockImplementation(
    async (url: string, options?: { params?: { p?: number } }) => {
      if (url.endsWith('/groups')) {
        return {
          data: {
            success: true,
            data: {
              revision: 1,
              items: [
                {
                  route: saved.group,
                  display_name: 'Public GPT',
                  enabled: false,
                },
              ],
            },
          },
        }
      }
      if (url.endsWith('/9')) {
        return {
          data: {
            success: true,
            data: { ...saved, name: 'Fresh channel detail' },
          },
        }
      }
      if (options?.params?.p === 2) {
        return {
          data: {
            success: true,
            data: {
              items: [{ ...saved, id: 10, name: 'Second page' }],
              total: 21,
            },
          },
        }
      }
      return { data: { success: true, data: { items: [saved], total: 21 } } }
    }
  )
})

afterEach(() => {
  cleanup()
  vi.useRealTimers()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

function mount(content: React.ReactNode) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  const view = render(
    <QueryClientProvider client={client}>{content}</QueryClientProvider>
  )
  return { ...view, client }
}

test('channel payload preserves a stored write-only key and automatic disable status, and requires new credentials for destination changes', () => {
  const row = { ...saved, status: 3 }
  const form = channelForm(row, 'Public GPT')
  expect(channelFormError(form, row)).toBeNull()
  expect(channelPayload(form, row)).not.toHaveProperty('key')
  expect(channelPayload(form, row)).not.toHaveProperty('status')
  expect(
    channelFormError({ ...form, base_url: 'https://other.example' }, row)
  ).toMatch('API key')
  expect(channelFormError({ ...form, type: 14 }, row)).toMatch('API key')
  expect(
    channelPayload({ ...form, key: ' new-key ', status: 1 }, row)
  ).toMatchObject({ key: 'new-key', status: 1 })
})

test('configuration rejects insecure endpoints, multiple keys, malformed mappings, and empty model lists', () => {
  const form = { ...channelForm(saved), key: 'key' }
  for (const base_url of [
    'http://upstream.example',
    'https://user:pass@upstream.example',
    'https://upstream.example:8443',
  ]) {
    expect(channelFormError({ ...form, base_url }, saved)).toMatch('HTTPS')
  }
  expect(channelFormError({ ...form, key: 'one\ntwo' }, saved)).toMatch(
    'one API key'
  )
  expect(
    channelFormError({ ...form, model_mapping: '{"model":3}' }, saved)
  ).toMatch('JSON object')
  expect(channelFormError({ ...form, models: '' }, saved)).toMatch(
    'at least one model'
  )
})

test('list exposes public groups and current-page search, fetches fresh detail, and paginates through real API parameters', async () => {
  const user = userEvent.setup()
  mount(<SelfOperatedChannelsSection subsiteId={7} />)
  expect(await screen.findByText('Private channel')).toBeVisible()
  expect(screen.getAllByText('Public GPT').length).toBeGreaterThan(0)
  expect(screen.queryByText('s7:ch-9')).not.toBeInTheDocument()
  await user.type(
    screen.getByRole('textbox', { name: 'Search channels on this page' }),
    'missing'
  )
  expect(screen.getByText('No matching channels on this page')).toBeVisible()
  await user.clear(
    screen.getByRole('textbox', { name: 'Search channels on this page' })
  )
  await user.click(screen.getByRole('button', { name: 'Edit Private channel' }))
  expect(await screen.findByDisplayValue('Fresh channel detail')).toBeVisible()
  expect(screen.getByLabelText('API key')).toHaveValue('')
  await user.click(screen.getByRole('button', { name: /^Cancel$/ }))
  await user.click(screen.getByRole('button', { name: 'Next' }))
  expect(await screen.findByText('Second page')).toBeVisible()
  expect(transport.get).toHaveBeenCalledWith(
    `/api${SELF_OPERATED_CHANNEL_PATH}`,
    expect.objectContaining({ params: { p: 2, page_size: 20 } })
  )
})

test('read failure has a working retry instead of a false empty state', async () => {
  transport.get.mockRejectedValueOnce(new Error('network fixture'))
  const user = userEvent.setup()
  mount(<SelfOperatedChannelsSection subsiteId={7} />)
  await user.click(await screen.findByRole('button', { name: 'Retry' }))
  expect(await screen.findByText('Private channel')).toBeVisible()
})

test('failed fresh detail never reopens a cached editor and retry obtains current configuration', async () => {
  const user = userEvent.setup()
  mount(<SelfOperatedChannelsSection subsiteId={7} />)
  await user.click(
    await screen.findByRole('button', { name: 'Edit Private channel' })
  )
  expect(await screen.findByDisplayValue('Fresh channel detail')).toBeVisible()
  await user.click(screen.getByRole('button', { name: /^Cancel$/ }))
  transport.get.mockRejectedValueOnce(new Error('detail fixture unavailable'))
  await user.click(screen.getByRole('button', { name: 'Edit Private channel' }))
  const retry = await screen.findByRole('button', { name: 'Retry' })
  expect(
    screen.queryByDisplayValue('Fresh channel detail')
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Save changes' })
  ).not.toBeInTheDocument()
  transport.get.mockResolvedValueOnce({
    data: { success: true, data: { ...saved, name: 'Current configuration' } },
  })
  await user.click(retry)
  expect(await screen.findByDisplayValue('Current configuration')).toBeVisible()
})

test('create binds a one-time proof to exact payload bytes and keeps the typed key out of query and mutation caches', async () => {
  const user = userEvent.setup()
  const close = vi.fn()
  const view = mount(
    <SelfOperatedChannelEditor subsiteId={7} onClose={close} />
  )
  await user.type(screen.getByLabelText('Channel name'), 'New channel')
  await user.type(screen.getByLabelText('Public group name'), 'Public group')
  await user.type(screen.getByLabelText('Base URL'), 'https://upstream.example')
  await user.type(screen.getByLabelText('API key'), 'typed-secret')
  await user.type(screen.getByLabelText('Models'), 'model-a')
  await user.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() => expect(close).toHaveBeenCalledTimes(1))
  const request = transport.request.mock.calls[0][0] as {
    data: string
    url: string
    headers: Record<string, string>
    singleUseAuthorization: boolean
  }
  expect(request.url).toBe(`/api${SELF_OPERATED_CHANNEL_PATH}`)
  expect(request.headers['X-Security-Proof']).toBe('single-use-proof')
  expect(request.singleUseAuthorization).toBe(true)
  const digest = Array.from(
    new Uint8Array(
      await webcrypto.subtle.digest(
        'SHA-256',
        new TextEncoder().encode(request.data)
      )
    ),
    (byte) => byte.toString(16).padStart(2, '0')
  ).join('')
  expect(verification.requestVerification).toHaveBeenCalledExactlyOnceWith({
    scope: 'subsite.manage',
    context: {
      subsite_id: 7,
      action: 'channel_create',
      target_id: 0,
      revision: 0,
      digest,
    },
  })
  expect(JSON.parse(request.data)).toMatchObject({
    key: 'typed-secret',
    public_name: 'Public group',
    status: 2,
  })
  expect(JSON.stringify(view.client.getQueryCache().getAll())).not.toContain(
    'typed-secret'
  )
  expect(view.client.getMutationCache().getAll()).toHaveLength(0)
})

test('editing omits blank credentials, and changing destination requires a replacement before verification', async () => {
  const user = userEvent.setup()
  mount(
    <SelfOperatedChannelEditor subsiteId={7} row={saved} onClose={vi.fn()} />
  )
  await user.clear(screen.getByLabelText('Base URL'))
  await user.type(screen.getByLabelText('Base URL'), 'https://other.example')
  await user.click(screen.getByRole('button', { name: 'Save changes' }))
  expect(await screen.findByRole('alert')).toHaveTextContent('Enter an API key')
  expect(verification.requestVerification).not.toHaveBeenCalled()
  await user.clear(screen.getByLabelText('Base URL'))
  await user.type(screen.getByLabelText('Base URL'), saved.base_url)
  await user.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() => expect(transport.request).toHaveBeenCalledTimes(1))
  const payload: unknown = JSON.parse(
    transport.request.mock.calls[0][0].data as string
  )
  expect(payload).not.toHaveProperty('key')
  expect(payload).not.toHaveProperty('public_name')
})

test('offers all twelve connectors and submits the exact selected wallet without falling back', async () => {
  expect(SELF_OPERATED_CONNECTORS).toHaveLength(12)
  expect(SELF_OPERATED_CONNECTORS).toEqual(
    expect.arrayContaining([
      expect.objectContaining({ type: 48, name: 'Grok' }),
      expect.objectContaining({ type: 35, name: 'MiniMax' }),
    ])
  )
  const user = userEvent.setup()
  mount(
    <SelfOperatedChannelEditor subsiteId={7} row={saved} onClose={vi.fn()} />
  )
  expect(screen.getByLabelText('Funding source')).toHaveValue('balance_only')
  await user.selectOptions(
    screen.getByLabelText('Funding source'),
    'bonus_only'
  )
  await user.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() => expect(transport.request).toHaveBeenCalledTimes(1))
  const request = transport.request.mock.calls[0][0] as { data: string }
  expect(JSON.parse(request.data)).toMatchObject({ funding_mode: 'bonus_only' })
  expect(
    channelFormSchema(saved).safeParse({
      ...channelForm(saved),
      funding_mode: 'fallback',
    }).success
  ).toBe(false)
  expect(
    channelForm({ ...saved, funding_mode: 'bonus_only' }).funding_mode
  ).toBe('bonus_only')
})

test('cancelled verification performs no channel mutation, and a network failure never automatically replays the proof', async () => {
  const user = userEvent.setup()
  verification.requestVerification.mockResolvedValueOnce(null)
  const close = vi.fn()
  mount(<SelfOperatedChannelEditor subsiteId={7} row={saved} onClose={close} />)
  await user.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() =>
    expect(verification.requestVerification).toHaveBeenCalledTimes(1)
  )
  expect(transport.request).not.toHaveBeenCalled()
  expect(close).not.toHaveBeenCalled()
  transport.request.mockRejectedValueOnce(new Error('connection interrupted'))
  await user.click(screen.getByRole('button', { name: 'Save changes' }))
  expect(await screen.findByRole('alert')).toBeVisible()
  expect(verification.requestVerification).toHaveBeenCalledTimes(2)
  expect(transport.request).toHaveBeenCalledTimes(1)
  expect(close).not.toHaveBeenCalled()
})

test('unsaved model preview uses typed credentials, aborts an old destination, and never saves candidates implicitly', async () => {
  let finishOld!: (value: unknown) => void
  transport.post.mockImplementationOnce(
    () =>
      new Promise((resolve) => {
        finishOld = resolve
      })
  )
  const user = userEvent.setup()
  mount(
    <SelfOperatedChannelEditor subsiteId={7} row={saved} onClose={vi.fn()} />
  )
  await user.type(screen.getByLabelText('API key'), 'first-key')
  await user.click(screen.getByRole('button', { name: 'Fetch models' }))
  const oldSignal = transport.post.mock.calls[0][2].signal as AbortSignal
  await user.clear(screen.getByLabelText('API key'))
  await user.type(screen.getByLabelText('API key'), 'second-key')
  expect(oldSignal.aborted).toBe(true)
  await user.click(screen.getByRole('button', { name: 'Fetch models' }))
  expect(await screen.findByText('fresh-model')).toBeVisible()
  await act(async () => {
    finishOld({ data: { success: true, data: ['stale-model'] } })
  })
  expect(screen.queryByText('stale-model')).not.toBeInTheDocument()
  expect(transport.post).toHaveBeenLastCalledWith(
    `/api${SELF_OPERATED_CHANNEL_PATH}/9/models/preview`,
    { type: 1, base_url: saved.base_url, key: 'second-key' },
    expect.objectContaining({ signal: expect.any(AbortSignal) })
  )
  expect(transport.request).not.toHaveBeenCalled()
})

test('visibility changes clear the typed secret, close the editor, and abort discovery', async () => {
  let resolvePreview!: (value: unknown) => void
  transport.post.mockImplementation(
    () =>
      new Promise((resolve) => {
        resolvePreview = resolve
      })
  )
  function Fixture() {
    const [open, setOpen] = useState(true)
    return open ? (
      <SelfOperatedChannelEditor
        subsiteId={7}
        row={saved}
        onClose={() => setOpen(false)}
      />
    ) : (
      <p>Closed</p>
    )
  }
  const user = userEvent.setup()
  mount(<Fixture />)
  await user.type(screen.getByLabelText('API key'), 'temporary-secret')
  await user.click(screen.getByRole('button', { name: 'Show API key' }))
  await user.click(screen.getByRole('button', { name: 'Fetch models' }))
  const signal = transport.post.mock.calls[0][2].signal as AbortSignal
  vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden')
  fireEvent(document, new Event('visibilitychange'))
  expect(await screen.findByText('Closed')).toBeVisible()
  expect(screen.queryByDisplayValue('temporary-secret')).not.toBeInTheDocument()
  expect(signal.aborted).toBe(true)
  await act(async () => {
    resolvePreview({ data: { success: true, data: ['late-model'] } })
  })
  expect(screen.queryByText('late-model')).not.toBeInTheDocument()
})

test('key visibility expires after sixty seconds without discarding the unsaved replacement', async () => {
  mount(
    <SelfOperatedChannelEditor subsiteId={7} row={saved} onClose={vi.fn()} />
  )
  fireEvent.change(screen.getByLabelText('API key'), {
    target: { value: 'replacement' },
  })
  vi.useFakeTimers()
  fireEvent.click(screen.getByRole('button', { name: 'Show API key' }))
  expect(screen.getByLabelText('API key')).toHaveAttribute('type', 'text')
  act(() => {
    vi.advanceTimersByTime(60_000)
  })
  expect(screen.getByLabelText('API key')).toHaveAttribute('type', 'password')
  expect(screen.getByLabelText('API key')).toHaveValue('replacement')
})

test('test results reflect server success and failure, and selection controls the real model request', async () => {
  const user = userEvent.setup()
  mount(
    <SelfOperatedChannelTestDialog
      row={{ ...saved, test_model: 'diagnostic-model' }}
      onClose={vi.fn()}
    />
  )
  expect(screen.getByLabelText('Model')).toHaveValue('diagnostic-model')
  await user.selectOptions(screen.getByLabelText('Model'), 'model-b')
  await user.click(screen.getByRole('button', { name: 'Start test' }))
  expect(await screen.findByRole('status')).toHaveTextContent('0.25 seconds')
  expect(transport.post).toHaveBeenCalledWith(
    `/api${SELF_OPERATED_CHANNEL_PATH}/9/test`,
    {},
    expect.objectContaining({ params: { model: 'model-b' } })
  )
  transport.post.mockResolvedValueOnce({
    data: { success: false, message: 'Channel test failed' },
  })
  await user.click(screen.getByRole('button', { name: 'Start test' }))
  expect(await screen.findByRole('alert')).toHaveTextContent(
    'Channel test failed'
  )
  expect(screen.queryByRole('status')).not.toBeInTheDocument()
})

test('deletion requires confirmation and binds the selected channel while cancellation makes no write', async () => {
  const user = userEvent.setup()
  mount(<SelfOperatedChannelsSection subsiteId={7} />)
  const menu = await screen.findByRole('button', {
    name: 'More actions for Private channel',
  })
  await user.click(menu)
  await user.click(await screen.findByRole('menuitem', { name: 'Delete' }))
  await user.click(screen.getByRole('button', { name: /^Cancel$/ }))
  expect(transport.request).not.toHaveBeenCalled()
  await user.click(menu)
  await user.click(await screen.findByRole('menuitem', { name: 'Delete' }))
  const confirm = screen.getByRole('alertdialog')
  await user.click(within(confirm).getByRole('button', { name: /^Delete$/ }))
  await waitFor(() => expect(transport.request).toHaveBeenCalledTimes(1))
  expect(transport.request.mock.calls[0][0]).toMatchObject({
    method: 'delete',
    url: `/api${SELF_OPERATED_CHANNEL_PATH}/9`,
    data: '{}',
  })
  expect(verification.requestVerification.mock.calls[0][0]).toMatchObject({
    context: {
      subsite_id: 7,
      action: 'channel_delete',
      target_id: 9,
      revision: 0,
    },
  })
})
