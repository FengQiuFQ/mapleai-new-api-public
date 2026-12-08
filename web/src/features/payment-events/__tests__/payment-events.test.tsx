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
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { PaymentEventsSection } from '..'

const verification = vi.hoisted(() => ({
  requestVerification: vi.fn(),
  cancel: vi.fn(),
}))
vi.mock(
  '@/features/auth/secure-verification/hooks/use-secure-verification',
  () => ({
    useSecureVerification: () => ({
      ...verification,
      dialogProps: {
        state: { phase: 'idle' },
        passkeyDomains: null,
        onCancel: verification.cancel,
        onRetry: vi.fn(),
        onInputChange: vi.fn(),
        onVerify: vi.fn(),
      },
    }),
  })
)

const row = {
  id: 17,
  provider: 'stripe',
  order_no: 'fixture-order',
  amount: '100',
  currency: 'USD',
  state: 'manual_review',
  attempts: 5,
  version: 8,
  updated_at: 1700000000,
}

function fixture() {
  const state = useAuthStore.getState()
  useAuthStore.setState({
    auth: {
      ...state.auth,
      user: { id: 1, username: 'root', role: 100 },
      session: {
        sid: 'fixture-session',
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
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: { items: [row] } },
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  return {
    client,
    ...render(
      <QueryClientProvider client={client}>
        <PaymentEventsSection />
      </QueryClientProvider>
    ),
  }
}

async function confirmReplay() {
  const user = userEvent.setup()
  await user.click(
    await screen.findByRole('button', { name: 'Replay verified event' })
  )
  const confirmation = await screen.findByRole('alertdialog')
  await user.click(
    within(confirmation).getByRole('button', { name: 'Continue' })
  )
}

afterEach(() => {
  vi.restoreAllMocks()
  verification.requestVerification.mockReset()
  verification.cancel.mockReset()
  useAuthStore.getState().auth.reset()
})

it('binds replay to the displayed event and revision after explicit confirmation', async () => {
  verification.requestVerification.mockResolvedValue({
    proof_token: 'fixture-proof',
  })
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, data: { ...row, state: 'completed' } },
  })
  const view = fixture()
  expect(await screen.findByText('fixture-order')).toBeVisible()
  expect(post).not.toHaveBeenCalled()
  await confirmReplay()
  await waitFor(() => expect(post).toHaveBeenCalledTimes(1))
  expect(verification.requestVerification).toHaveBeenCalledWith({
    scope: 'payment.event.replay',
    context: { event_id: 17, version: 8 },
  })
  expect(post).toHaveBeenCalledWith(
    '/api/admin/payment-events/17/replay',
    { version: 8 },
    expect.objectContaining({
      headers: { 'X-Security-Proof': 'fixture-proof' },
      singleUseAuthorization: true,
    })
  )
  expect(view.client.getMutationCache().getAll()).toEqual([])
})

it('does not submit after verification is cancelled', async () => {
  verification.requestVerification.mockResolvedValue(null)
  const post = vi.spyOn(api, 'post')
  fixture()
  await confirmReplay()
  await waitFor(() =>
    expect(verification.requestVerification).toHaveBeenCalledTimes(1)
  )
  expect(post).not.toHaveBeenCalled()
  expect(
    screen.getByRole('button', { name: 'Replay verified event' })
  ).toBeEnabled()
})

it.each(['unmount', 'session change'] as const)(
  'ignores a late proof after %s',
  async (mode) => {
    let resolveProof!: (proof: { proof_token: string }) => void
    verification.requestVerification.mockReturnValue(
      new Promise((resolve) => {
        resolveProof = resolve
      })
    )
    const post = vi.spyOn(api, 'post')
    const view = fixture()
    await confirmReplay()
    await waitFor(() =>
      expect(verification.requestVerification).toHaveBeenCalledTimes(1)
    )
    if (mode === 'unmount') view.unmount()
    else act(() => useAuthStore.getState().auth.reset())
    await act(async () => {
      resolveProof({ proof_token: 'late-proof' })
      await Promise.resolve()
    })
    expect(post).not.toHaveBeenCalled()
    expect(verification.cancel).toHaveBeenCalled()
  }
)

it('keeps a list failure distinct from an empty event history', async () => {
  fixture()
  expect(await screen.findByText('fixture-order')).toBeVisible()
  vi.mocked(api.get).mockRejectedValue(new Error('Fixture unavailable'))
  await userEvent.setup().click(screen.getByRole('button', { name: 'Refresh' }))
  expect(await screen.findByRole('button', { name: 'Retry' })).toBeVisible()
  expect(screen.getByText('fixture-order')).toBeVisible()
  expect(screen.queryByText('No payment events')).not.toBeInTheDocument()
})
