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
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { CryptoAdminSection } from '../crypto-admin-section'
import { CryptoConfigForm } from '../crypto-config-form'
import { CryptoWalletSection } from '../crypto-wallet-section'
import type {
  CryptoPaymentConfigResponse,
  CryptoPaymentOptions,
  CryptoPaymentOrder,
} from '../types'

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
const prepared = {
  scope: 'crypto.merchant.manage',
  context: { action: 'configure', order_id: '', digest: 'a'.repeat(64) },
}
verification.requestVerification.mockResolvedValue({
  proof_token: 'fixture-proof',
})

const options: CryptoPaymentOptions = {
  enabled: true,
  currency: 'USD',
  token: 'USDT',
  network: 'trc20',
  minimum: '1',
  maximum: '10000',
  credit_usd_per_unit: '1',
  order_ttl_minutes: 15,
}
const pending: CryptoPaymentOrder = {
  id: '11111111111111111111111111111111',
  user_id: 1,
  amount: '1.23',
  currency: 'USD',
  token: 'USDT',
  network: 'trc20',
  credit_usd: '1.23',
  credit_quota: 615000,
  status: 'pending',
  payment_url: 'https://upstream.example/pay/order',
  provider_trade_no: 'fixture-trade',
  created_at: 1700000000,
  expires_at: 9999999999,
  recovery_attempts: 0,
}

function renderPayment(
  enabled = true,
  orders: CryptoPaymentOrder[] = [],
  selectedOrder = pending
) {
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/user/crypto-payment/options') {
      return { data: { success: true, data: { ...options, enabled } } }
    }
    if (url === '/api/user/crypto-payment/orders') {
      return { data: { success: true, data: orders } }
    }
    if (url === `/api/user/crypto-payment/orders/${selectedOrder.id}`) {
      return { data: { success: true, data: selectedOrder } }
    }
    throw new Error('Unexpected payment fixture request')
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  const view = render(
    <QueryClientProvider client={client}>
      <CryptoWalletSection />
    </QueryClientProvider>
  )
  return { client, ...view }
}

afterEach(() => {
  vi.restoreAllMocks()
  verification.requestVerification
    .mockReset()
    .mockResolvedValue({ proof_token: 'fixture-proof' })
  verification.cancel.mockReset()
  useAuthStore.getState().auth.reset()
})

describe('crypto checkout', () => {
  it('hides checkout when disabled and the user has no orders', async () => {
    const view = renderPayment(false)
    await waitFor(() => expect(view.client.isFetching()).toBe(0))
    expect(
      screen.queryByRole('heading', { name: 'Crypto payments' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Create payment order' })
    ).not.toBeInTheDocument()
  })

  it('keeps historical orders visible after checkout is disabled', async () => {
    renderPayment(false, [pending])
    expect(
      await screen.findByRole('heading', { name: 'Crypto payments' })
    ).toBeVisible()
    expect(
      screen.getByRole('table', { name: 'Crypto payment orders' })
    ).toBeVisible()
    expect(
      screen.queryByRole('button', { name: 'Create payment order' })
    ).not.toBeInTheDocument()
  })

  it('preserves the exact amount string and opens only the server payment link', async () => {
    const user = userEvent.setup()
    renderPayment()
    const post = vi
      .spyOn(api, 'post')
      .mockResolvedValue({ data: { success: true, data: pending } })
    await user.type(
      await screen.findByLabelText('Payment amount (USD)'),
      '1.23'
    )
    await user.click(
      screen.getByRole('button', { name: 'Create payment order' })
    )
    const link = await screen.findByRole('link', { name: 'Open payment page' })
    expect(link).toHaveAttribute('href', pending.payment_url)
    expect(link).toHaveAttribute('rel', 'noopener noreferrer')
    expect(post).toHaveBeenCalledWith(
      '/api/user/crypto-payment/orders',
      expect.objectContaining({
        amount: '1.23',
        request_id: expect.stringMatching(/^[a-z0-9-]{36}$/),
      })
    )
    expect(
      screen.getByText(
        'Wallet balance changes only after the server verifies payment. Returning from checkout is not a confirmation.'
      )
    ).toBeVisible()
    expect(screen.queryByText('Credited')).not.toBeInTheDocument()
  })

  it('reuses the request identifier after a lost response rather than creating a second order', async () => {
    const user = userEvent.setup()
    renderPayment()
    const post = vi
      .spyOn(api, 'post')
      .mockRejectedValueOnce(new Error('Lost response'))
      .mockResolvedValueOnce({ data: { success: true, data: pending } })
    await user.type(
      await screen.findByLabelText('Payment amount (USD)'),
      '1.23'
    )
    await user.click(
      screen.getByRole('button', { name: 'Create payment order' })
    )
    await waitFor(() =>
      expect(
        screen.getByRole('button', { name: 'Create payment order' })
      ).toBeEnabled()
    )
    await user.click(
      screen.getByRole('button', { name: 'Create payment order' })
    )
    await screen.findByRole('link', { name: 'Open payment page' })
    expect(post).toHaveBeenCalledTimes(2)
    expect(post.mock.calls[0]?.[1]).toEqual(post.mock.calls[1]?.[1])
  })

  it('shows provider reconciliation without another payment action after an unknown creation result', async () => {
    const user = userEvent.setup()
    const uncertain = {
      ...pending,
      status: 'manual_review' as const,
      payment_url: '',
    }
    renderPayment(true, [uncertain], uncertain)
    await user.click(await screen.findByRole('button', { name: 'Details' }))
    expect(
      await screen.findByText(
        'The provider may have received this order. Contact support with its order number; do not repeat the same payment.'
      )
    ).toBeVisible()
    expect(
      screen.queryByRole('link', { name: 'Open payment page' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Cancel order' })
    ).not.toBeInTheDocument()
  })

  it('keeps verified payments pending without offering another payment after recovery attempts are exhausted', async () => {
    const user = userEvent.setup()
    const verified = {
      ...pending,
      status: 'paid' as const,
      recovery_attempts: 5,
    }
    renderPayment(true, [verified], verified)
    await user.click(await screen.findByRole('button', { name: 'Details' }))
    expect(
      await screen.findByText(
        'Payment is verified. Wallet credit is pending. Contact support with the order number if it remains pending.'
      )
    ).toBeVisible()
    expect(
      screen.queryByRole('link', { name: 'Open payment page' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Cancel order' })
    ).not.toBeInTheDocument()
  })

  it('never renders a non HTTPS payment destination as an actionable link', async () => {
    const user = userEvent.setup()
    const malformed = { ...pending, payment_url: 'javascript:alert(1)' }
    renderPayment(true, [malformed], malformed)
    await user.click(await screen.findByRole('button', { name: 'Details' }))
    await screen.findByRole('dialog')
    expect(
      screen.queryByRole('link', { name: 'Open payment page' })
    ).not.toBeInTheDocument()
  })
})

describe('crypto merchant configuration', () => {
  it.each(['success', 'failure'] as const)(
    'keeps a new signing secret out of mutation cache during and after %s',
    async (outcome) => {
      const user = userEvent.setup()
      const config: CryptoPaymentConfigResponse = {
        secret_configured: true,
        valid: true,
        configuration: {
          ...options,
          enabled: false,
          merchant_id: 'fixture',
          api_base: 'https://upstream.example',
          notify_url: 'https://site.example/api/crypto-payment/notify',
          return_url: 'https://site.example/wallet',
        },
      }
      let settle!: () => void
      const prepare = vi
        .spyOn(api, 'post')
        .mockResolvedValue({ data: { success: true, data: prepared } })
      const put = vi.spyOn(api, 'put').mockImplementation(
        () =>
          new Promise((resolve, reject) => {
            settle = () =>
              outcome === 'success'
                ? resolve({ data: { success: true, data: config } })
                : reject(new Error('Fixture save failed'))
          })
      )
      const client = new QueryClient({
        defaultOptions: { mutations: { retry: false } },
      })
      render(
        <QueryClientProvider client={client}>
          <CryptoConfigForm config={config} />
        </QueryClientProvider>
      )
      await user.type(
        screen.getByLabelText('Merchant signing secret'),
        'fixture-private-secret'
      )
      await user.click(screen.getByRole('button', { name: 'Save changes' }))
      await waitFor(() => expect(put).toHaveBeenCalledTimes(1))
      expect(prepare.mock.calls[0]?.[1]).toBe(put.mock.calls[0]?.[1])
      expect(put.mock.calls[0]?.[2]).toMatchObject({
        headers: { 'X-Security-Proof': 'fixture-proof' },
        singleUseAuthorization: true,
      })
      expect(client.getMutationCache().getAll()).toEqual([])
      expect(
        screen.getByRole('button', { name: 'Save changes' })
      ).toBeDisabled()
      settle()
      await waitFor(() =>
        expect(
          screen.getByRole('button', { name: 'Save changes' })
        ).toBeEnabled()
      )
      expect(screen.getByLabelText('Merchant signing secret')).toHaveValue('')
      expect(client.getMutationCache().getAll()).toEqual([])
      expect(JSON.stringify(client.getQueryCache().getAll())).not.toContain(
        'fixture-private-secret'
      )
    }
  )

  it('saves a blank credential as preserve existing and never fills the password field from configuration', async () => {
    const user = userEvent.setup()
    const config: CryptoPaymentConfigResponse = {
      secret_configured: true,
      valid: true,
      configuration: {
        ...options,
        enabled: false,
        merchant_id: 'fixture',
        api_base: 'https://upstream.example',
        notify_url: 'https://site.example/api/crypto-payment/notify',
        return_url: 'https://site.example/wallet',
      },
    }
    const put = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true, data: config } })
    vi.spyOn(api, 'post').mockResolvedValue({
      data: { success: true, data: prepared },
    })
    const client = new QueryClient({
      defaultOptions: { mutations: { retry: false } },
    })
    render(
      <QueryClientProvider client={client}>
        <CryptoConfigForm config={config} />
      </QueryClientProvider>
    )
    expect(screen.getByLabelText('Merchant signing secret')).toHaveValue('')
    expect(
      screen.getByPlaceholderText('Configured; leave blank to keep')
    ).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Save changes' }))
    await waitFor(() => expect(put).toHaveBeenCalledTimes(1))
    expect(JSON.parse(String(put.mock.calls[0]?.[1]))).toEqual({
      configuration: config.configuration,
      secret: '',
      clear_secret: false,
    })
    expect(put.mock.calls[0]?.[2]).toMatchObject({
      headers: { 'X-Security-Proof': 'fixture-proof' },
    })
    expect(screen.getByLabelText('Merchant signing secret')).toHaveValue('')
  })

  it('requires explicit provider reconciliation before closing an uncertain checkout', async () => {
    const user = userEvent.setup()
    const config: CryptoPaymentConfigResponse = {
      secret_configured: false,
      valid: true,
      configuration: {
        ...options,
        enabled: false,
        merchant_id: '',
        api_base: '',
        notify_url: '',
        return_url: '',
      },
    }
    const unresolved = {
      ...pending,
      status: 'manual_review' as const,
      payment_url: '',
    }
    vi.spyOn(api, 'get').mockImplementation(async (url) => {
      if (url === '/api/admin/crypto-payment/config') {
        return { data: { success: true, data: config } }
      }
      if (url === '/api/admin/crypto-payment/orders') {
        return { data: { success: true, data: [unresolved] } }
      }
      throw new Error('Unexpected payment fixture request')
    })
    const post = vi.spyOn(api, 'post').mockImplementation(async (url) => ({
      data: {
        success: true,
        data:
          url === '/api/admin/crypto-payment/prepare'
            ? {
                ...prepared,
                context: {
                  ...prepared.context,
                  action: 'close_review',
                  order_id: pending.id,
                },
              }
            : null,
      },
    }))
    const client = new QueryClient({
      defaultOptions: {
        queries: { retry: false },
        mutations: { retry: false },
      },
    })
    render(
      <QueryClientProvider client={client}>
        <CryptoAdminSection />
      </QueryClientProvider>
    )
    await user.click(
      await screen.findByRole('button', { name: 'Close after reconciliation' })
    )
    const confirmation = await screen.findByRole('alertdialog')
    expect(
      within(confirmation).getByText(
        'I checked the provider and want to close this unresolved checkout. Late verified payments are still credited.'
      )
    ).toBeVisible()
    expect(post).not.toHaveBeenCalled()
    await user.click(
      within(confirmation).getByRole('button', { name: 'Continue' })
    )
    await waitFor(() =>
      expect(post).toHaveBeenCalledWith(
        `/api/admin/crypto-payment/orders/${pending.id}/close-review`,
        JSON.stringify({ provider_checked: true }),
        expect.objectContaining({
          headers: expect.objectContaining({
            'X-Security-Proof': 'fixture-proof',
          }),
        })
      )
    )
  })
})
