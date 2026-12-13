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

import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, afterEach, describe, test, expect, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { useKeySecretOperation } from '../../hooks/use-key-secret-operation'
import type { ApiKey } from '../../types'
import { ApiKeyCell } from '../api-keys-cells'
import { ApiKeysProvider, useApiKeys } from '../api-keys-provider'

const RAW = 'sk-direct-fixture-0123456789abcdef'
const TOKEN: ApiKey = {
  id: 7,
  name: 'fixture',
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
}
let write: ReturnType<typeof vi.fn>
let calls: string[]
function signIn(id = 1, sid = 'session', subsite = 0) {
  useAuthStore.getState().auth.setBundle({
    user: { id, username: `fixture-${id}`, role: 1, subsite_id: subsite },
    access_token: 'fixture-access',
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
function Consumer() {
  const keys = useApiKeys()
  const operation = useKeySecretOperation()
  return (
    <>
      <ApiKeyCell apiKey={TOKEN} />
      <button
        type='button'
        onClick={() => keys.rememberCreatedKeys([{ ...TOKEN, key: RAW }])}
      >
        Create fixture
      </button>
      <button type='button' onClick={() => void keys.resolveRealKey(7)}>
        Resolve
      </button>
      <button
        type='button'
        onClick={() =>
          void operation
            .create({
              name: 'direct',
              expired_time: -1,
              unlimited_quota: true,
              remain_quota: 0,
              model_limits_enabled: false,
              model_limits: '',
              allow_ips: '',
              allow_user_quota_query: true,
              auto_groups: [],
              cross_group_retry: false,
              group: 'default',
            })
            .then((result) => result && keys.rememberCreatedKeys([result.data]))
        }
      >
        Create direct
      </button>
      <output data-testid='cache'>{JSON.stringify(keys.resolvedKeys)}</output>
    </>
  )
}
function mount() {
  return render(
    <ApiKeysProvider>
      <Consumer />
    </ApiKeysProvider>
  )
}
beforeEach(() => {
  vi.stubGlobal('crypto', webcrypto)
  signIn()
  calls = []
  write = vi.fn().mockResolvedValue(undefined)
  Object.defineProperty(navigator, 'clipboard', {
    configurable: true,
    value: { writeText: write },
  })
  vi.spyOn(api, 'post').mockImplementation(async (path) => {
    calls.push(path)
    if (path === '/api/token/7/key') {
      return { data: { success: true, data: { key: RAW } } }
    }
    if (path === '/api/token/') {
      return { data: { success: true, data: { ...TOKEN, key: RAW } } }
    }
    throw new Error(`Unexpected request ${path}`)
  })
})
afterEach(() => {
  vi.unstubAllGlobals()
})

describe('direct personal key actions', () => {
  test('clicking copy fetches and copies the actual key without a dialog or verification', async () => {
    mount()
    fireEvent.click(screen.getByRole('button', { name: 'Copy API key' }))
    await waitFor(() => expect(write).toHaveBeenCalledWith(RAW))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Copied!' })).toBeVisible()
    expect(calls).toEqual(['/api/token/7/key'])
    expect(localStorage.getItem('api-key')).toBeNull()
  })
  test('viewing a key shows the full value rather than a security management screen', async () => {
    mount()
    fireEvent.click(screen.getByText('sk-****cdef'))
    expect(
      await screen.findByRole('textbox', { name: 'Full API Key' })
    ).toHaveValue(RAW)
    expect(screen.queryByText('Key security')).not.toBeInTheDocument()
    expect(screen.queryByText('Rotate key')).not.toBeInTheDocument()
    expect(calls).toEqual(['/api/token/7/key'])
  })
  test('creation goes straight to the existing authenticated create endpoint', async () => {
    mount()
    fireEvent.click(screen.getByRole('button', { name: 'Create direct' }))
    expect(
      await screen.findByRole('textbox', { name: 'Full API Key' })
    ).toHaveValue(RAW)
    expect(calls).toEqual(['/api/token/'])
    expect(screen.queryByText('Security verification')).not.toBeInTheDocument()
    expect(screen.queryByText('Save for later')).not.toBeInTheDocument()
  })
  test('newly created keys copy directly from memory', async () => {
    mount()
    fireEvent.click(screen.getByRole('button', { name: 'Create fixture' }))
    fireEvent.click(screen.getAllByRole('button', { name: 'Copy API key' })[0])
    await waitFor(() => expect(write).toHaveBeenCalledWith(RAW))
    expect(calls).toEqual([])
  })
  test('expired memory reloads the same key without an unlock step', async () => {
    mount()
    fireEvent.click(screen.getByRole('button', { name: 'Resolve' }))
    await waitFor(() => expect(calls).toHaveLength(1))
    const now = Date.now()
    vi.spyOn(Date, 'now').mockReturnValue(now + 91_000)
    fireEvent.click(screen.getByRole('button', { name: 'Copy API key' }))
    await waitFor(() => expect(write).toHaveBeenCalledWith(RAW))
    expect(calls).toEqual(['/api/token/7/key', '/api/token/7/key'])
  })
  test('historical hash-only keys restore the same value once, then finish the pending copy', async () => {
    vi.mocked(api.post).mockImplementation(async (path, data) => {
      calls.push(path)
      const supplied = data as { key?: string }
      if (supplied.key) return { data: { success: true, data: { key: RAW } } }
      return {
        data: {
          success: false,
          code: 'TOKEN_KEY_RESTORE_REQUIRED',
          data: { envelope: null },
        },
      }
    })
    mount()
    fireEvent.click(screen.getByRole('button', { name: 'Copy API key' }))
    const input = await screen.findByLabelText('Saved API key')
    expect(screen.queryByText('Rotate key')).not.toBeInTheDocument()
    fireEvent.change(input, { target: { value: RAW } })
    fireEvent.click(screen.getByRole('button', { name: 'Continue' }))
    await waitFor(() => expect(write).toHaveBeenCalledWith(RAW))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(calls).toEqual(['/api/token/7/key', '/api/token/7/key'])
  })
  test('cancelling restore does not create, rotate or copy anything', async () => {
    vi.mocked(api.post).mockResolvedValue({
      data: { success: false, code: 'TOKEN_KEY_RESTORE_REQUIRED' },
    })
    mount()
    fireEvent.click(screen.getByRole('button', { name: 'Copy API key' }))
    await screen.findByLabelText('Saved API key')
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(write).not.toHaveBeenCalled()
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })
  test.each(['account', 'session', 'tenant'])(
    'a late response after changing %s is discarded',
    async (change) => {
      let complete!: (value: unknown) => void
      vi.mocked(api.post).mockImplementation(
        () =>
          new Promise((resolve) => {
            complete = resolve
          })
      )
      mount()
      fireEvent.click(screen.getByRole('button', { name: 'Copy API key' }))
      act(() =>
        signIn(
          change === 'account' ? 2 : 1,
          change === 'session' ? 'new-session' : 'session',
          change === 'tenant' ? 9 : 0
        )
      )
      await act(async () =>
        complete({ data: { success: true, data: { key: RAW } } })
      )
      expect(write).not.toHaveBeenCalled()
      expect(screen.getByTestId('cache')).not.toHaveTextContent(RAW)
    }
  )
  test('clipboard failure exposes the value for manual copying, never reports success', async () => {
    write.mockRejectedValue(new Error('clipboard blocked'))
    Object.defineProperty(document, 'execCommand', {
      configurable: true,
      value: vi.fn(() => false),
    })
    mount()
    fireEvent.click(screen.getByRole('button', { name: 'Copy API key' }))
    expect(
      await screen.findByRole('textbox', { name: 'Full API Key' })
    ).toHaveValue(RAW)
    expect(screen.getByRole('alert')).toHaveTextContent('Copy failed')
    expect(
      screen.queryByRole('button', { name: 'Copied!' })
    ).not.toBeInTheDocument()
  })
})
