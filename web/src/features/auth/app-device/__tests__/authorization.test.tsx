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
import { cleanup, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { AppDeviceAuthorization } from '..'
import { renderAuthPage } from '../../__tests__/fixtures'

const requestID = 'a'.repeat(64)
const authorization = {
  request_id: requestID,
  user_code: 'ABCD-EFGH',
  client: 'maple_code',
  device_name: 'Pixel fixture',
  expires_at: 2000000000,
  operation: {
    scope: 'app.device.authorize',
    context: { request_id: requestID },
  },
}
const initialAuth = useAuthStore.getState()
const initialConfig = useSystemConfigStore.getState()

beforeEach(() => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'device-owner', role: 1 })
  useSystemConfigStore.getState().setLoading(false)
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  useAuthStore.setState(initialAuth, true)
  useSystemConfigStore.setState(initialConfig, true)
})

it('shows the code, device, account and permission before making an authorization decision', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: authorization },
  })
  const post = vi.spyOn(api, 'post')
  renderAuthPage(<AppDeviceAuthorization initialCode='ABCD-EFGH' />)
  expect(await screen.findByText('Pixel fixture')).toBeInTheDocument()
  expect(screen.getByText('ABCD-EFGH')).toBeInTheDocument()
  expect(screen.getByText('device-owner')).toBeInTheDocument()
  expect(
    screen.getByText(
      'This application can manage your account and inference API keys. Confirm that the code matches your application.'
    )
  ).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Authorize' })).toBeEnabled()
  expect(post).not.toHaveBeenCalled()
})

it('denies the request explicitly without starting a verification ceremony', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: authorization },
  })
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true, data: { approved: false } } })
  renderAuthPage(<AppDeviceAuthorization initialCode='ABCD-EFGH' />)
  await userEvent.click(await screen.findByRole('button', { name: 'Deny' }))
  expect(await screen.findByRole('status')).toHaveTextContent(
    'Authorization denied.'
  )
  expect(post).toHaveBeenCalledWith(
    '/api/app/device/deny',
    { request_id: requestID },
    expect.any(Object)
  )
})

it('requires the existing password proof before approving the exact displayed request', async () => {
  vi.spyOn(api, 'get').mockImplementation((url) =>
    Promise.resolve({
      data: {
        success: true,
        data:
          url === '/api/verify/methods'
            ? {
                scope: 'app.device.authorize',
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
                proof_token: 'fixture-proof',
                scope: 'app.device.authorize',
                method: 'password',
                expires_at: 2000000000,
              }
            : { approved: true },
      },
    })
  )
  renderAuthPage(<AppDeviceAuthorization initialCode='ABCD-EFGH' />)
  await userEvent.click(
    await screen.findByRole('button', { name: 'Authorize' })
  )
  const password = await screen.findByLabelText('Password', {
    selector: 'input',
  })
  expect(post).not.toHaveBeenCalled()
  await userEvent.type(password, 'fixture-password')
  await userEvent.click(screen.getByRole('button', { name: 'Verify' }))
  expect(await screen.findByRole('status')).toHaveTextContent(
    'Application authorized. Return to your application.'
  )
  expect(post).toHaveBeenLastCalledWith(
    '/api/app/device/approve',
    { request_id: requestID },
    expect.objectContaining({
      headers: { 'X-Security-Proof': 'fixture-proof' },
    })
  )
})

it('shows an expired request without offering an authorization button', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: false,
      code: 'APP_DEVICE_INVALID',
      message: 'Device authorization is invalid or has expired.',
    },
  })
  renderAuthPage(<AppDeviceAuthorization initialCode='ABCD-EFGH' />)
  expect(
    await screen.findByText('Device authorization is invalid or has expired.')
  ).toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Authorize' })
  ).not.toBeInTheDocument()
})

it('validates a manually entered code before looking up the request', async () => {
  const get = vi
    .spyOn(api, 'get')
    .mockResolvedValue({ data: { success: true, data: authorization } })
  renderAuthPage(<AppDeviceAuthorization />)
  const input = await screen.findByLabelText('Device code')
  await userEvent.type(input, 'invalid')
  await userEvent.click(screen.getByRole('button', { name: 'Continue' }))
  expect(await screen.findByRole('alert')).toHaveTextContent(
    'Enter the code shown in your application.'
  )
  expect(get).not.toHaveBeenCalled()
  await userEvent.clear(input)
  await userEvent.type(input, 'ABCD-EFGH')
  await userEvent.click(screen.getByRole('button', { name: 'Continue' }))
  await waitFor(() =>
    expect(screen.getByText('Pixel fixture')).toBeInTheDocument()
  )
})
