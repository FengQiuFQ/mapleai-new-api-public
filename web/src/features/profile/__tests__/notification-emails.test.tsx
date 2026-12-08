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
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { handleServerError } from '@/lib/handle-server-error'

import { NotificationEmails } from '../components/notification-emails'

vi.mock('@/lib/handle-server-error', () => ({ handleServerError: vi.fn() }))

const primary = {
  id: 0,
  email: 'account@example.com',
  primary: true,
  enabled: true,
}
const extra = {
  id: 11,
  email: 'extra@example.com',
  primary: false,
  enabled: true,
}

function renderEmails() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={client}>
      <NotificationEmails userId={7} />
    </QueryClientProvider>
  )
}

beforeEach(() => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: [primary] },
  } as never)
})

afterEach(() => vi.restoreAllMocks())

describe('verified notification email management', () => {
  it('verifies a separate mailbox with the returned single-use flow and clears the code', async () => {
    const user = userEvent.setup()
    const post = vi
      .spyOn(api, 'post')
      .mockResolvedValueOnce({
        data: {
          success: true,
          data: {
            flow_token: 'opaque-flow',
            email: extra.email,
            expires_at: Date.now() / 1000 + 600,
            resend_at: Date.now() / 1000 + 60,
          },
        },
      } as never)
      .mockResolvedValueOnce({ data: { success: true } } as never)
    renderEmails()
    await screen.findByText(primary.email)
    await user.type(
      screen.getByLabelText('Add notification email'),
      extra.email
    )
    await user.click(
      screen.getByRole('button', { name: 'Send verification code' })
    )
    await user.type(await screen.findByLabelText('Verification code'), '123456')
    await user.click(screen.getByRole('button', { name: 'Verify email' }))
    await waitFor(() => expect(post).toHaveBeenCalledTimes(2))
    expect(post.mock.calls[1]).toEqual([
      '/api/user/notification-emails/confirm',
      { flow_token: 'opaque-flow', code: '123456' },
    ])
    await waitFor(() =>
      expect(
        screen.queryByLabelText('Verification code')
      ).not.toBeInTheDocument()
    )
    expect(screen.getByLabelText('Add notification email')).toHaveValue('')
    expect(localStorage.getItem('opaque-flow')).toBeNull()
  })

  it('disables an expired flow and retains the input when confirmation is rejected', async () => {
    const user = userEvent.setup()
    vi.spyOn(api, 'post').mockResolvedValueOnce({
      data: {
        success: true,
        data: {
          flow_token: 'expired-flow',
          email: extra.email,
          expires_at: 1,
          resend_at: 0,
        },
      },
    } as never)
    renderEmails()
    await user.type(
      screen.getByLabelText('Add notification email'),
      extra.email
    )
    await user.click(
      screen.getByRole('button', { name: 'Send verification code' })
    )
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Verification code has expired'
    )
    expect(screen.getByRole('button', { name: 'Verify email' })).toBeDisabled()
  })

  it('toggles the primary recipient and removes only an additional recipient', async () => {
    const user = userEvent.setup()
    vi.mocked(api.get).mockResolvedValue({
      data: { success: true, data: [primary, extra] },
    } as never)
    const patch = vi
      .spyOn(api, 'patch')
      .mockResolvedValue({ data: { success: true } } as never)
    const remove = vi
      .spyOn(api, 'delete')
      .mockResolvedValue({ data: { success: true } } as never)
    renderEmails()
    await screen.findByText(extra.email)
    expect(
      screen.queryByRole('button', {
        name: `Remove notification email ${primary.email}`,
      })
    ).not.toBeInTheDocument()
    await user.click(screen.getByRole('switch', { name: primary.email }))
    await waitFor(() =>
      expect(patch).toHaveBeenCalledWith('/api/user/notification-emails/0', {
        enabled: false,
      })
    )
    await waitFor(() =>
      expect(
        screen.getByRole('button', {
          name: `Remove notification email ${extra.email}`,
        })
      ).toBeEnabled()
    )
    await user.click(
      screen.getByRole('button', {
        name: `Remove notification email ${extra.email}`,
      })
    )
    await waitFor(() =>
      expect(remove).toHaveBeenCalledWith('/api/user/notification-emails/11')
    )
  })

  it('reports business failure without showing a verification form', async () => {
    const user = userEvent.setup()
    vi.spyOn(api, 'post').mockResolvedValue({
      data: { success: false, message: 'Delivery failed' },
    } as never)
    renderEmails()
    await user.type(
      screen.getByLabelText('Add notification email'),
      extra.email
    )
    await user.click(
      screen.getByRole('button', { name: 'Send verification code' })
    )
    await waitFor(() => expect(handleServerError).toHaveBeenCalled())
    expect(screen.queryByLabelText('Verification code')).not.toBeInTheDocument()
    expect(screen.getByLabelText('Add notification email')).toHaveValue(
      extra.email
    )
  })
})
