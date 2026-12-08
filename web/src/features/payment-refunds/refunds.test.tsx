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
import {
  act,
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { PaymentRefundSection } from './index'

const verification = vi.hoisted(() => ({
  requestVerification: vi.fn(),
  cancel: vi.fn(),
}))
vi.mock(
  '@/features/auth/secure-verification/hooks/use-secure-verification',
  () => ({
    useSecureVerification: () => ({ ...verification, dialogProps: {} }),
  })
)
vi.mock(
  '@/features/auth/secure-verification/components/secure-verification-dialog',
  () => ({ SecureVerificationDialog: () => null })
)

let sessionSequence = 0
function fixture(admin = false) {
  const auth = useAuthStore.getState().auth
  useAuthStore.setState({
    auth: {
      ...auth,
      user: { id: 1, username: 'fixture', role: admin ? 100 : 1 },
      session: {
        sid: `refund-session-${++sessionSequence}`,
        current: true,
        login_method: 'password',
        ip: '',
        user_agent: '',
        created_at: 1,
        last_active_at: 1,
        expires_at: 9999999999,
      },
    },
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  return {
    client,
    ...render(
      <QueryClientProvider client={client}>
        <PaymentRefundSection admin={admin} />
      </QueryClientProvider>
    ),
  }
}
async function fillRequest() {
  const user = userEvent.setup()
  await user.click(
    await screen.findByRole('button', { name: 'Request refund' })
  )
  const dialog = await screen.findByRole('dialog')
  await user.type(within(dialog).getByLabelText('Order ID'), '17')
  await waitFor(() =>
    expect(within(dialog).getByText(/Paid.*20/)).toBeVisible()
  )
  await user.type(within(dialog).getByLabelText('Refund amount'), '15')
  await user.type(within(dialog).getByLabelText('Reason'), 'Unused balance')
  return { user, dialog }
}
beforeEach(() => {
  window.sessionStorage.clear()
  verification.requestVerification.mockResolvedValue({
    proof_token: 'fixture-proof',
  })
  vi.spyOn(api, 'get').mockImplementation(async (url: string) => ({
    data: {
      success: true,
      data: url.includes('/source?')
        ? {
            kind: 'topup',
            id: '17',
            refund_supported: true,
            amount_unit: 'minor',
            currency_exponent: 2,
            currency: 'USD',
            display_paid_amount: '20',
            display_refunded_amount: '0',
          }
        : { items: [] },
    },
  }))
})
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  verification.requestVerification.mockReset()
  verification.cancel.mockReset()
  useAuthStore.getState().auth.reset()
})

it('submits the native amount and keeps user force/deduct fixed without caching the write', async () => {
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: {
      success: true,
      data: { id: 9, version: 1, state: 'pending_review' },
    },
  })
  const view = fixture()
  const { user, dialog } = await fillRequest()
  await user.click(
    within(dialog).getByRole('button', { name: 'Request refund' })
  )
  await waitFor(() => expect(post).toHaveBeenCalledTimes(1))
  expect(post).toHaveBeenCalledWith(
    '/api/user/payment-refunds',
    expect.objectContaining({
      source_kind: 'topup',
      source_id: '17',
      amount: '1500',
      reason: 'Unused balance',
      force: false,
      deduct: true,
      idempotency_key: expect.any(String),
    }),
    expect.objectContaining({
      singleUseAuthorization: true,
      signal: expect.any(AbortSignal),
    })
  )
  expect(verification.requestVerification).not.toHaveBeenCalled()
  expect(view.client.getMutationCache().getAll()).toEqual([])
})

it('keeps an uncertain request blocked across dialog reopen and only reads its status', async () => {
  const post = vi
    .spyOn(api, 'post')
    .mockRejectedValue(new Error('fixture lost response'))
  const view = fixture()
  const { user, dialog } = await fillRequest()
  await user.click(
    within(dialog).getByRole('button', { name: 'Request refund' })
  )
  await screen.findByText(
    'The refund result is unknown. Refresh its status before another submission.'
  )
  await user.click(within(dialog).getByRole('button', { name: 'Close' }))
  await user.click(screen.getByRole('button', { name: 'Request refund' }))
  const reopened = await screen.findByRole('dialog')
  await user.type(within(reopened).getByLabelText('Order ID'), '17')
  await waitFor(() =>
    expect(within(reopened).getByText(/Paid.*20/)).toBeVisible()
  )
  expect(
    within(reopened).getByRole('button', { name: 'Request refund' })
  ).toBeDisabled()
  await user.click(within(reopened).getByRole('button', { name: 'Refresh' }))
  await waitFor(() => expect(view.client.isFetching()).toBe(0))
  expect(post).toHaveBeenCalledTimes(1)
})

it.each(['session', 'role', 'subsite'] as const)(
  'retires a refund proof on a %s change before dispatch',
  async (change) => {
    let resolveProof!: (value: { proof_token: string }) => void
    verification.requestVerification.mockReturnValue(
      new Promise((resolve) => {
        resolveProof = resolve
      })
    )
    const post = vi.spyOn(api, 'post')
    fixture(true)
    const { user, dialog } = await fillRequest()
    await user.click(
      within(dialog).getByRole('button', { name: 'Request refund' })
    )
    await waitFor(() =>
      expect(verification.requestVerification).toHaveBeenCalled()
    )
    await act(async () => {
      const auth = useAuthStore.getState().auth
      if (!auth.user || !auth.session) {
        throw new Error('Fixture identity is missing')
      }
      useAuthStore.setState({
        auth: {
          ...auth,
          session: {
            ...auth.session,
            sid: change === 'session' ? 'next-session' : auth.session.sid,
          },
          user: {
            ...auth.user,
            role: change === 'role' ? 10 : auth.user.role,
            subsite_id: change === 'subsite' ? 2 : auth.user.subsite_id,
          },
        },
      })
      resolveProof({ proof_token: 'retired-proof' })
    })
    expect(post).not.toHaveBeenCalled()
    expect(verification.cancel).toHaveBeenCalled()
  }
)

it('retires an unknown configuration draft and requires real readback before another write', async () => {
  const user = userEvent.setup()
  const baselineGet = vi.mocked(api.get).getMockImplementation()
  if (!baselineGet) throw new Error('Fixture GET implementation is missing')
  let configReads = 0
  vi.mocked(api.get).mockImplementation(async (...args) => {
    if (args[0].endsWith('/payment-refunds/config')) {
      configReads++
      if (configReads > 1) throw new Error('Fixture readback failed')
      return {
        data: {
          success: true,
          data: {
            version: 7,
            stripe_enabled: false,
            epay_enabled: false,
            allow_user_refund: false,
            allow_subsite_refund: false,
          },
        },
      }
    }
    return baselineGet(...args)
  })
  const put = vi
    .spyOn(api, 'put')
    .mockRejectedValue(new Error('Fixture lost response'))
  fixture(true)
  await user.click(
    await screen.findByRole('checkbox', { name: 'Enable Stripe refunds' })
  )
  await user.click(screen.getByRole('button', { name: 'Save refund settings' }))
  await waitFor(() => expect(configReads).toBe(2))
  await waitFor(() =>
    expect(
      screen.queryByRole('button', { name: 'Save refund settings' })
    ).not.toBeInTheDocument()
  )
  expect(put).toHaveBeenCalledTimes(1)
  expect(verification.requestVerification).toHaveBeenCalledWith({
    scope: 'payment.refund.config',
    context: {
      version: 7,
      stripe_enabled: true,
      epay_enabled: false,
      allow_user_refund: false,
      allow_subsite_refund: false,
    },
  })
})
