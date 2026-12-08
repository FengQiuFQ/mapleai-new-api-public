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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { Backups } from '..'
import { executeBackupOperation, prepareBackupOperation } from '../api'

const mocks = vi.hoisted(() => ({ verify: vi.fn(), cancel: vi.fn() }))
vi.mock('@/features/auth/secure-verification', () => ({
  useSecureVerification: () => ({
    requestVerification: mocks.verify,
    cancel: mocks.cancel,
    dialogProps: {},
  }),
  SecureVerificationDialog: () => null,
}))
vi.mock('@/lib/handle-server-error', () => ({ handleServerError: vi.fn() }))

const operation = {
  scope: 'backup.manage',
  context: {
    action: 's3_config',
    record_id: '',
    revision: 3,
    digest: 'a'.repeat(64),
  },
}
const configuration = {
  enabled: true,
  restore_allowed: false,
  restore_disabled_reason:
    'Application restore requires SQLite; restore other database engines offline',
  encryption_key_configured: true,
  database_engine: 'sqlite',
  s3_configured: false,
  github_configured: false,
  s3: {
    endpoint: '',
    region: 'auto',
    bucket: '',
    access_key_id: '',
    prefix: 'backups/',
    force_path_style: false,
  },
  github: {
    repository: '',
    tag_prefix: 'mapleai-backup',
    api_base_url: 'https://api.github.com',
  },
}
function response<T>(data: T) {
  return { data: { success: true, data } }
}
function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>((yes) => {
    resolve = yes
  })
  return { promise, resolve }
}
function renderBackups() {
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false, gcTime: 0 },
      mutations: { retry: false },
    },
  })
  return {
    client,
    ...render(
      <QueryClientProvider client={client}>
        <Backups />
      </QueryClientProvider>
    ),
  }
}
beforeEach(() => {
  vi.restoreAllMocks()
  mocks.verify.mockReset()
  mocks.cancel.mockReset()
  mocks.verify.mockResolvedValue({ proof_token: 'fixture-proof' })
  vi.spyOn(api, 'get').mockImplementation(async (url) =>
    response(url.endsWith('/config') ? configuration : [])
  )
  vi.spyOn(api, 'post').mockImplementation(async (url) =>
    response(url.endsWith('/prepare') ? operation : configuration.s3)
  )
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'root-fixture', role: 100 })
})
afterEach(() => {
  useAuthStore.getState().auth.reset()
  vi.restoreAllMocks()
})

it('explains the actual runtime restriction when application restore is disabled', async () => {
  renderBackups()
  expect(
    await screen.findByText(configuration.restore_disabled_reason)
  ).toBeInTheDocument()
})

it('submits the identical raw body with the prepared revision and single-use proof', async () => {
  const raw = '{"secret_access_key":"fixture-secret","bucket":"private"}'
  const signal = new AbortController().signal
  await prepareBackupOperation('s3_config', '', raw, signal)
  await executeBackupOperation('s3_config', '', 3, raw, 'fixture-proof', signal)
  expect(vi.mocked(api.post).mock.calls.map((call) => call[1])).toEqual([
    raw,
    raw,
  ])
  expect(vi.mocked(api.post).mock.calls[1]?.[2]).toMatchObject({
    params: { record_id: '', revision: 3 },
    headers: { 'X-Security-Proof': 'fixture-proof' },
    singleUseAuthorization: true,
    signal,
  })
})

it('clears credentials after saving without putting them into query or mutation caches', async () => {
  const { client } = renderBackups()
  const secret = await screen.findByLabelText('Secret access key')
  fireEvent.change(secret, { target: { value: 'fixture-private-credential' } })
  fireEvent.click(screen.getAllByRole('button', { name: 'Save changes' })[0])
  await waitFor(() => expect(api.post).toHaveBeenCalledTimes(2))
  await waitFor(() =>
    expect(screen.getByLabelText('Secret access key')).toHaveValue('')
  )
  expect(mocks.verify).toHaveBeenCalledWith(expect.objectContaining(operation))
  expect(client.getMutationCache().getAll()).toHaveLength(0)
  expect(
    JSON.stringify(
      client
        .getQueryCache()
        .getAll()
        .map((query) => query.state.data)
    )
  ).not.toContain('fixture-private-credential')
})

it('clears credentials and does not execute when verification is cancelled', async () => {
  mocks.verify.mockResolvedValue(null)
  renderBackups()
  fireEvent.change(await screen.findByLabelText('Secret access key'), {
    target: { value: 'fixture-secret' },
  })
  fireEvent.click(screen.getAllByRole('button', { name: 'Save changes' })[0])
  await waitFor(() => expect(mocks.verify).toHaveBeenCalledTimes(1))
  await waitFor(() =>
    expect(screen.getByLabelText('Secret access key')).toHaveValue('')
  )
  expect(api.post).toHaveBeenCalledTimes(1)
})

it.each(['unmount', 'account'] as const)(
  'retires late prepare after %s',
  async (kind) => {
    const gate = deferred<ReturnType<typeof response>>()
    vi.mocked(api.post).mockReturnValue(gate.promise)
    const view = renderBackups()
    await screen.findByLabelText('Secret access key')
    fireEvent.click(screen.getAllByRole('button', { name: 'Save changes' })[0])
    await waitFor(() => expect(api.post).toHaveBeenCalledTimes(1))
    if (kind === 'unmount') {
      view.unmount()
    } else {
      act(() =>
        useAuthStore
          .getState()
          .auth.setUser({ id: 2, username: 'next-fixture', role: 100 })
      )
    }
    await act(async () => {
      gate.resolve(response(operation))
      await Promise.resolve()
    })
    expect(mocks.verify).not.toHaveBeenCalled()
    expect(api.post).toHaveBeenCalledTimes(1)
    expect(vi.mocked(api.post).mock.calls[0]?.[2]?.signal?.aborted).toBe(true)
  }
)

it('retires a late proof after an account switches away and back', async () => {
  const gate = deferred<{ proof_token: string }>()
  mocks.verify.mockReturnValue(gate.promise)
  renderBackups()
  await screen.findByLabelText('Secret access key')
  fireEvent.click(screen.getAllByRole('button', { name: 'Save changes' })[0])
  await waitFor(() => expect(mocks.verify).toHaveBeenCalledTimes(1))
  act(() => {
    useAuthStore
      .getState()
      .auth.setUser({ id: 2, username: 'next-fixture', role: 100 })
    useAuthStore
      .getState()
      .auth.setUser({ id: 1, username: 'root-fixture', role: 100 })
  })
  await act(async () => {
    gate.resolve({ proof_token: 'stale-proof' })
    await Promise.resolve()
  })
  expect(api.post).toHaveBeenCalledTimes(1)
  expect(mocks.cancel).toHaveBeenCalled()
})

it('keeps the disabled deployment visible without fetching records or offering storage edits', async () => {
  vi.mocked(api.get).mockResolvedValue(
    response({ enabled: false, restore_allowed: false })
  )
  renderBackups()
  expect(
    await screen.findByText('Backups are disabled in deployment settings')
  ).toBeInTheDocument()
  expect(screen.queryByLabelText('Secret access key')).not.toBeInTheDocument()
  expect(api.get).toHaveBeenCalledTimes(1)
})

it('renders a failed configuration as an explicit retry state', async () => {
  vi.mocked(api.get).mockRejectedValue(new Error('fixture unavailable'))
  renderBackups()
  expect(await screen.findByRole('alert')).toHaveTextContent(
    'Failed to load backup settings'
  )
  expect(screen.getByRole('button', { name: 'Retry' })).toBeEnabled()
  expect(screen.queryByLabelText('Secret access key')).not.toBeInTheDocument()
})

it('clears secret inputs when a request fails', async () => {
  vi.mocked(api.post).mockRejectedValue(new Error('fixture connection failure'))
  renderBackups()
  fireEvent.change(await screen.findByLabelText('Secret access key'), {
    target: { value: 'fixture-secret' },
  })
  fireEvent.click(screen.getAllByRole('button', { name: 'Save changes' })[0])
  await waitFor(() => expect(api.post).toHaveBeenCalledTimes(1))
  await waitFor(() =>
    expect(screen.getByLabelText('Secret access key')).toHaveValue('')
  )
})

it('clears idle secret inputs when the browser account changes', async () => {
  renderBackups()
  fireEvent.change(await screen.findByLabelText('Secret access key'), {
    target: { value: 'fixture-secret' },
  })
  fireEvent.change(screen.getByLabelText('GitHub access token'), {
    target: { value: 'fixture-token' },
  })
  act(() =>
    useAuthStore
      .getState()
      .auth.setUser({ id: 2, username: 'next-fixture', role: 100 })
  )
  expect(screen.getByLabelText('Secret access key')).toHaveValue('')
  expect(screen.getByLabelText('GitHub access token')).toHaveValue('')
})

it('confirms the specific remote archive before requesting one-use deletion verification', async () => {
  const record = {
    id: 'a'.repeat(32),
    file_name: 'fixture-backup.db.gz',
    backup_type: 'sqlite',
    status: 'completed',
    size_bytes: 1024,
    started_at: '2026-12-07T00:00:00Z',
    encrypted: false,
    sha256: 'b'.repeat(64),
  }
  vi.mocked(api.get).mockImplementation(async (url) =>
    response(url.endsWith('/config') ? configuration : [record])
  )
  renderBackups()
  fireEvent.click(await screen.findByRole('button', { name: 'Delete' }))
  expect(await screen.findByRole('alertdialog')).toHaveTextContent(
    record.file_name
  )
  expect(api.post).not.toHaveBeenCalled()
  fireEvent.click(screen.getByRole('button', { name: 'Confirm delete' }))
  await waitFor(() => expect(api.post).toHaveBeenCalledTimes(2))
  expect(vi.mocked(api.post).mock.calls[1]?.[0]).toMatch(/\/execute\/delete$/)
  expect(vi.mocked(api.post).mock.calls[1]?.[2]?.params).toMatchObject({
    record_id: record.id,
  })
})

it('requires both restore confirmations and binds the selected archive digest', async () => {
  const record = {
    id: 'a'.repeat(32),
    file_name: 'fixture-backup.db.gz',
    backup_type: 'sqlite',
    status: 'completed',
    size_bytes: 1024,
    started_at: '2026-12-07T00:00:00Z',
    encrypted: false,
    sha256: 'b'.repeat(64),
  }
  vi.mocked(api.get).mockImplementation(async (url) =>
    response(
      url.endsWith('/config')
        ? { ...configuration, restore_allowed: true }
        : [record]
    )
  )
  renderBackups()
  fireEvent.click(await screen.findByRole('button', { name: 'Restore' }))
  const confirm = await screen.findByRole('button', { name: 'Confirm restore' })
  expect(confirm).toBeDisabled()
  fireEvent.change(screen.getByLabelText(/Type the backup ID to confirm/), {
    target: { value: record.id },
  })
  expect(confirm).toBeDisabled()
  expect(api.post).not.toHaveBeenCalled()
  fireEvent.click(
    screen.getByRole('checkbox', {
      name: 'I have verified the archive and stopped external database tools',
    })
  )
  expect(confirm).toBeEnabled()
  fireEvent.click(confirm)
  await waitFor(() => expect(api.post).toHaveBeenCalledTimes(2))
  expect(vi.mocked(api.post).mock.calls[1]?.[0]).toMatch(/\/execute\/restore$/)
  expect(vi.mocked(api.post).mock.calls[1]?.[1]).toBe(
    JSON.stringify({
      confirm_record: record.id,
      confirm_digest: record.sha256,
      acknowledged: true,
    })
  )
})
