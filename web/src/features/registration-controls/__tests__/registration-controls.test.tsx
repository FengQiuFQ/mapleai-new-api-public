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
import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { toast } from 'sonner'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { RegistrationEmailBlacklist, RegistrationInvitations } from '..'

const verification = vi.hoisted(() => ({
  requestVerification: vi.fn(),
  cancel: vi.fn(),
  dialogProps: {},
}))
vi.mock('../../auth/secure-verification/hooks/use-secure-verification', () => ({
  useSecureVerification: () => verification,
}))
vi.mock(
  '../../auth/secure-verification/components/secure-verification-dialog',
  () => ({
    SecureVerificationDialog: () => null,
  })
)

const invitation = {
  id: 19,
  name: 'Release',
  code_prefix: 'invite',
  status: 'active',
  expires_at: 0,
  version: 4,
}
const ok = <T,>(data: T) => ({ data: { success: true, data } })
function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>((done) => {
    resolve = done
  })
  return { promise, resolve }
}
function identity(id = 1) {
  useAuthStore
    .getState()
    .auth.setUser({ id, username: 'root', role: 100, subsite_id: 0 })
}

beforeEach(() => {
  identity()
  verification.requestVerification
    .mockReset()
    .mockResolvedValue({ proof_token: 'proof-once' })
  verification.cancel.mockClear()
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url.endsWith('/policy')) return ok({ required: false }) as never
    if (url.endsWith('/registration-email-blacklist')) {
      return ok({ emails: ['blocked@example.com'] }) as never
    }
    return ok({ items: [invitation], total: 1 }) as never
  })
})
afterEach(() => {
  vi.restoreAllMocks()
  useAuthStore.getState().auth.reset('idle')
})

it('binds generated codes to the exact proof and wire and clears the one-time output on identity change', async () => {
  const user = userEvent.setup()
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue(ok([{ invitation, code: 'raw-once' }]))
  render(<RegistrationInvitations />)
  await screen.findByText('Release')
  await user.type(screen.getByLabelText('Name'), '  Batch  ')
  await user.clear(screen.getByLabelText('Quantity'))
  await user.type(screen.getByLabelText('Quantity'), '2')
  await user.click(
    screen.getByRole('button', { name: 'Generate invitation codes' })
  )
  expect(verification.requestVerification).toHaveBeenCalledWith(
    expect.objectContaining({
      scope: 'admin.registration-invitation.manage',
      context: { action: 'generate', name: 'Batch', count: 2, expires_at: 0 },
    })
  )
  expect(post).toHaveBeenCalledWith(
    '/api/user/registration-invitations',
    { name: 'Batch', count: 2, expires_at: 0 },
    expect.objectContaining({
      headers: { 'X-Security-Proof': 'proof-once' },
      singleUseAuthorization: true,
    })
  )
  expect(
    await screen.findByLabelText(
      'Save these codes now. They are shown only once.'
    )
  ).toHaveValue('raw-once')
  expect(localStorage.getItem('raw-once')).toBeNull()
  act(() => identity(2))
  await waitFor(() =>
    expect(screen.queryByDisplayValue('raw-once')).not.toBeInTheDocument()
  )
})

it('updates and deletes using the displayed invitation version', async () => {
  const user = userEvent.setup()
  const put = vi.spyOn(api, 'put').mockResolvedValue(ok(null))
  const remove = vi.spyOn(api, 'delete').mockResolvedValue(ok(null))
  render(<RegistrationInvitations />)
  await screen.findByText('Release')
  await user.click(screen.getByRole('button', { name: 'Edit' }))
  expect(screen.getByLabelText('Quantity')).toBeDisabled()
  await user.clear(screen.getByLabelText('Name'))
  await user.type(screen.getByLabelText('Name'), 'Renamed')
  await user.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(put).toHaveBeenCalledTimes(1))
  expect(verification.requestVerification).toHaveBeenLastCalledWith(
    expect.objectContaining({
      context: {
        action: 'update',
        invitation_id: 19,
        name: 'Renamed',
        status: 'active',
        expires_at: 0,
        expected_version: 4,
      },
    })
  )
  expect(put.mock.calls[0]?.[1]).toEqual({
    name: 'Renamed',
    status: 'active',
    expires_at: 0,
    expected_version: 4,
  })
  await user.click(await screen.findByRole('button', { name: 'Delete' }))
  await waitFor(() => expect(remove).toHaveBeenCalledTimes(1))
  expect(remove.mock.calls[0]?.[1]).toMatchObject({
    params: { expected_version: 4 },
    singleUseAuthorization: true,
  })
})

it('does not dispatch an old activation after proof completion', async () => {
  const user = userEvent.setup()
  const proof = deferred<{ proof_token: string }>()
  verification.requestVerification.mockReturnValue(proof.promise)
  const post = vi.spyOn(api, 'post').mockResolvedValue(ok([]))
  render(<RegistrationInvitations />)
  await screen.findByText('Release')
  await user.type(screen.getByLabelText('Name'), 'Batch')
  await user.click(
    screen.getByRole('button', { name: 'Generate invitation codes' })
  )
  act(() => identity(2))
  await act(async () => {
    proof.resolve({ proof_token: 'old-proof' })
  })
  expect(post).not.toHaveBeenCalled()
  expect(screen.getByLabelText('Name')).toBeEnabled()
})

it('leaves an unknown generation result unreplayed', async () => {
  const user = userEvent.setup()
  const error = vi.spyOn(toast, 'error').mockImplementation(() => 'toast')
  const post = vi
    .spyOn(api, 'post')
    .mockRejectedValue(new Error('Connection closed'))
  render(<RegistrationInvitations />)
  await screen.findByText('Release')
  await user.type(screen.getByLabelText('Name'), 'Batch')
  await user.click(
    screen.getByRole('button', { name: 'Generate invitation codes' })
  )
  await waitFor(() => expect(error).toHaveBeenCalled())
  expect(post).toHaveBeenCalledTimes(1)
  expect(
    screen.queryByLabelText('Save these codes now. They are shown only once.')
  ).not.toBeInTheDocument()
  expect(
    screen.getByRole('button', { name: 'Generate invitation codes' })
  ).toBeEnabled()
})

it('isolates late reads from a retired administrator', async () => {
  const old =
    deferred<
      ReturnType<typeof ok<{ items: (typeof invitation)[]; total: number }>>
    >()
  vi.mocked(api.get).mockImplementation((url) =>
    url.endsWith('/policy')
      ? (Promise.resolve(ok({ required: false })) as never)
      : (old.promise as never)
  )
  render(<RegistrationInvitations />)
  act(() => identity(2))
  vi.mocked(api.get).mockImplementation(
    async (url) =>
      ok(
        url.endsWith('/policy')
          ? { required: true }
          : { items: [{ ...invitation, name: 'Current' }], total: 1 }
      ) as never
  )
  act(() => identity(3))
  await screen.findByText('Current')
  await act(async () => {
    old.resolve(ok({ items: [invitation], total: 1 }))
  })
  expect(screen.queryByText('Release')).not.toBeInTheDocument()
  expect(screen.getByRole('switch')).toBeChecked()
})

it('normalizes the blacklist and previews accounts without disabling them', async () => {
  const user = userEvent.setup()
  const put = vi
    .spyOn(api, 'put')
    .mockResolvedValue(ok({ emails: ['a@example.com', 'b@example.com'] }))
  const post = vi.spyOn(api, 'post').mockResolvedValue(ok({ items: [] }))
  render(<RegistrationEmailBlacklist />)
  const input = await screen.findByLabelText('One email address per line')
  await waitFor(() => expect(input).toBeEnabled())
  await user.clear(input)
  await user.type(input, ' B@example.com\na@example.com\nb@example.com ')
  await user.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(put).toHaveBeenCalledTimes(1))
  expect(verification.requestVerification).toHaveBeenCalledWith(
    expect.objectContaining({
      scope: 'admin.email-blacklist.manage',
      context: { action: 'policy', emails: ['a@example.com', 'b@example.com'] },
    })
  )
  await user.click(
    screen.getByRole('button', { name: 'Find matching accounts' })
  )
  await waitFor(() => expect(post).toHaveBeenCalledTimes(1))
  expect(post.mock.calls[0]?.[0]).toBe(
    '/api/user/registration-email-blacklist/matches'
  )
  expect(verification.requestVerification).toHaveBeenCalledTimes(1)
})

it('binds only selected accounts and preserves committed cache warnings without replay', async () => {
  const user = userEvent.setup()
  const warning = vi.spyOn(toast, 'warning').mockImplementation(() => 'toast')
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValueOnce(
      ok({
        items: [
          {
            id: 9,
            username: 'nine',
            email: 'blocked@example.com',
            subsite_id: 0,
          },
          {
            id: 2,
            username: 'two',
            email: 'blocked@example.com',
            subsite_id: 0,
          },
          {
            id: 5,
            username: 'five',
            email: 'blocked@example.com',
            subsite_id: 0,
          },
        ],
      })
    )
    .mockResolvedValueOnce(ok({ affected: 2, cache_warning: true }))
  render(<RegistrationEmailBlacklist />)
  await waitFor(() =>
    expect(
      screen.getByRole('button', { name: 'Find matching accounts' })
    ).toBeEnabled()
  )
  await user.click(
    screen.getByRole('button', { name: 'Find matching accounts' })
  )
  await user.click(
    await screen.findByRole('checkbox', { name: 'nine · blocked@example.com' })
  )
  await user.click(
    screen.getByRole('checkbox', { name: 'two · blocked@example.com' })
  )
  await user.click(
    screen.getByRole('button', { name: 'Disable selected accounts' })
  )
  await waitFor(() => expect(warning).toHaveBeenCalled())
  expect(verification.requestVerification).toHaveBeenCalledWith(
    expect.objectContaining({
      scope: 'admin.email-blacklist.manage',
      context: { action: 'disable', user_ids: [2, 9] },
    })
  )
  expect(post.mock.calls[1]).toEqual([
    '/api/user/registration-email-blacklist/disable',
    { user_ids: [2, 9] },
    expect.objectContaining({
      singleUseAuthorization: true,
      headers: { 'X-Security-Proof': 'proof-once' },
    }),
  ])
  expect(post).toHaveBeenCalledTimes(2)
  expect(screen.getByText('five · blocked@example.com')).toBeInTheDocument()
  expect(
    screen.queryByText('nine · blocked@example.com')
  ).not.toBeInTheDocument()
})
