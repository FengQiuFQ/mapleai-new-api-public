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
import { act, cleanup, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { AppTokenProofAuthorization } from '..'
import { renderAuthPage } from '../../__tests__/fixtures'

const requestID = 'A'.repeat(43)
const authorization = {
  request_id: requestID,
  expires_at: 2000000000,
  operation: {
    scope: 'app.token.create.approve',
    context: {
      request_id: requestID,
      operation: {
        scope: 'token.create',
        context: {
          action: 'create',
          digest: 'a'.repeat(64),
          preference_version: 1,
          token_ids: [],
          credential_versions: [],
        },
      },
    },
  },
}
const initialAuth = useAuthStore.getState()
const initialConfig = useSystemConfigStore.getState()

beforeEach(() => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'proof-owner', role: 1 })
  useSystemConfigStore.getState().setLoading(false)
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  useAuthStore.setState(initialAuth, true)
  useSystemConfigStore.setState(initialConfig, true)
})

it('shows the account and request ID without implicitly approving the key request', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: authorization },
  })
  const post = vi.spyOn(api, 'post')
  renderAuthPage(<AppTokenProofAuthorization requestID={requestID} />)
  expect(await screen.findByText(requestID)).toBeInTheDocument()
  expect(screen.getByText('proof-owner')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Approve' })).toBeEnabled()
  expect(post).not.toHaveBeenCalled()
})

it('denies explicitly without starting the security verification ceremony', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: authorization },
  })
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true, data: { approved: false } } })
  renderAuthPage(<AppTokenProofAuthorization requestID={requestID} />)
  await userEvent.click(await screen.findByRole('button', { name: 'Deny' }))
  expect(await screen.findByRole('status')).toHaveTextContent(
    'Authorization denied.'
  )
  expect(post).toHaveBeenCalledWith(
    '/api/app/token/proof/deny',
    { request_id: requestID },
    expect.any(Object)
  )
})

it('uses the existing verification dialog with the exact bridge operation before approving', async () => {
  vi.spyOn(api, 'get').mockImplementation((url) =>
    Promise.resolve({
      data: {
        success: true,
        data:
          url === '/api/verify/methods'
            ? {
                scope: 'app.token.create.approve',
                methods: [{ method: 'password', available: true }],
                oauth_providers: [],
                password_encryption_enabled: false,
              }
            : authorization,
      },
    })
  )
  const post = vi.spyOn(api, 'post').mockImplementation((url) =>
    Promise.resolve({
      data: {
        success: true,
        data:
          url === '/api/verify'
            ? {
                proof_token: 'browser-proof',
                method: 'password',
                scope: 'app.token.create.approve',
                expires_at: 2000000000,
              }
            : { approved: true },
      },
    })
  )
  renderAuthPage(<AppTokenProofAuthorization requestID={requestID} />)
  await userEvent.click(await screen.findByRole('button', { name: 'Approve' }))
  const password = await screen.findByLabelText('Password', {
    selector: 'input',
  })
  expect(post).not.toHaveBeenCalled()
  await userEvent.type(password, 'fixture-password')
  await userEvent.click(screen.getByRole('button', { name: 'Verify' }))
  expect(await screen.findByRole('status')).toHaveTextContent(
    'API key request approved. Return to your application.'
  )
  expect(post).toHaveBeenCalledWith(
    '/api/verify',
    expect.objectContaining(authorization.operation),
    expect.any(Object)
  )
  expect(post).toHaveBeenLastCalledWith(
    '/api/app/token/proof/approve',
    { request_id: requestID },
    expect.objectContaining({
      headers: { 'X-Security-Proof': 'browser-proof' },
    })
  )
})

it('shows a server-side account mismatch without rendering approval actions', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: false,
      code: 'SECURITY_ACTION_FORBIDDEN',
      message: 'You do not have permission to perform this action.',
    },
  })
  renderAuthPage(<AppTokenProofAuthorization requestID={requestID} />)
  expect(
    await screen.findByText(
      'You do not have permission to perform this action.'
    )
  ).toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Approve' })
  ).not.toBeInTheDocument()
})

it('disables both actions while the explicit denial is in flight', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: authorization },
  })
  let complete: (value: {
    data: { success: true; data: { approved: false } }
  }) => void = () => {}
  vi.spyOn(api, 'post').mockImplementation(
    () =>
      new Promise((resolve) => {
        complete = resolve
      })
  )
  renderAuthPage(<AppTokenProofAuthorization requestID={requestID} />)
  await userEvent.click(await screen.findByRole('button', { name: 'Deny' }))
  expect(screen.getByRole('button', { name: 'Approve' })).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Deny' })).toBeDisabled()
  await act(async () => {
    complete({ data: { success: true, data: { approved: false } } })
  })
  expect(await screen.findByRole('status')).toHaveTextContent(
    'Authorization denied.'
  )
})

it('drops a verification result after the signed-in account changes', async () => {
  vi.spyOn(api, 'get').mockImplementation((url) =>
    Promise.resolve({
      data: {
        success: true,
        data:
          url === '/api/verify/methods'
            ? {
                scope: 'app.token.create.approve',
                methods: [{ method: 'password', available: true }],
                oauth_providers: [],
                password_encryption_enabled: false,
              }
            : authorization,
      },
    })
  )
  let complete: (value: {
    data: {
      success: true
      data: {
        proof_token: string
        method: string
        scope: string
        expires_at: number
      }
    }
  }) => void = () => {}
  const post = vi.spyOn(api, 'post').mockImplementation(
    () =>
      new Promise((resolve) => {
        complete = resolve
      })
  )
  renderAuthPage(<AppTokenProofAuthorization requestID={requestID} />)
  await userEvent.click(await screen.findByRole('button', { name: 'Approve' }))
  await userEvent.type(
    await screen.findByLabelText('Password', { selector: 'input' }),
    'fixture-password'
  )
  await userEvent.click(screen.getByRole('button', { name: 'Verify' }))
  await act(async () => {
    useAuthStore
      .getState()
      .auth.setUser({ id: 2, username: 'new-account', role: 1 })
  })
  expect(await screen.findByText('new-account')).toBeInTheDocument()
  await act(async () => {
    complete({
      data: {
        success: true,
        data: {
          proof_token: 'late-proof',
          method: 'password',
          scope: 'app.token.create.approve',
          expires_at: 2000000000,
        },
      },
    })
  })
  expect(post).toHaveBeenCalledTimes(1)
  expect(post).not.toHaveBeenCalledWith(
    '/api/app/token/proof/approve',
    expect.anything(),
    expect.anything()
  )
  expect(screen.queryByRole('status')).not.toBeInTheDocument()
})
