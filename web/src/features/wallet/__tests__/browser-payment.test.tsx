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
import { render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { NativePaymentDialog } from '../components/dialogs/native-payment-dialog'
import { nativePaymentIdentity } from '../lib/native-payment'
import { PaymentView } from '../payment-view'
import type { NativePaymentOrder } from '../types'

vi.mock('@/lib/api', () => ({ api: { get: vi.fn(), post: vi.fn() } }))
vi.mock('qrcode.react', () => ({
  QRCodeSVG: (props: { value: string; title: string }) => (
    <svg data-value={props.value}>
      <title>{props.title}</title>
    </svg>
  ),
}))

const order: NativePaymentOrder = {
  order_id: 'browser-order',
  kind: 'topup',
  amount: '100.00',
  currency: 'CNY',
  payment_method: 'alipay',
  status: 'pending',
  action: 'browser_submit',
  action_expires_at: Math.floor(Date.now() / 1000) + 300,
  ticket: 'fixture-browser-ticket',
  checkout_url:
    'https://checkout.example/api/pay/submit?out_trade_no=browser-order&money=100.00&sign=fixture-signature',
}

beforeEach(() => {
  vi.mocked(api.get).mockResolvedValue({ data: { success: true, data: order } })
})
afterEach(() => {
  vi.restoreAllMocks()
  vi.clearAllMocks()
  vi.unstubAllGlobals()
  window.history.replaceState({}, '', '/')
})

test.each(['alipay', 'wxpay'])(
  '%s QR and payment link open the signed checkout directly without a local launch page',
  async (method) => {
    render(
      <NativePaymentDialog
        session={{
          identity: nativePaymentIdentity(),
          order: { ...order, payment_method: method },
        }}
        onClose={vi.fn()}
      />
    )
    const svg = screen.getByTitle('Scan to pay').closest('svg')
    const qr = new URL(svg?.getAttribute('data-value') || '')
    expect(qr.href).toBe(order.checkout_url)
    expect(qr.hash).toBe('')
    const link = screen.getByRole('link', {
      name:
        method === 'alipay'
          ? 'Continue payment in Alipay'
          : 'Continue payment in WeChat',
    })
    expect(link).toHaveAttribute('href', order.checkout_url)
    expect(link).toHaveAttribute('rel', 'noopener noreferrer')
    expect(link).toHaveAttribute('referrerpolicy', 'no-referrer')
    expect(document.querySelector('form')).toBeNull()
    expect(api.post).not.toHaveBeenCalled()
    expect(document.body.innerHTML).not.toContain('/app/payment#')
    expect(document.querySelector('iframe, img[src]')).toBeNull()
    await waitFor(() => expect(api.get).toHaveBeenCalledOnce())
  }
)

test.each([
  ['expired', order.checkout_url, Math.floor(Date.now() / 1000) - 1],
  ['unsafe URL', 'javascript:alert(1)', order.action_expires_at],
  [
    'embedded credentials',
    'https://user:password@checkout.example/pay',
    order.action_expires_at,
  ],
] as const)(
  '%s never exposes a scannable checkout or direct payment link',
  async (_name, checkoutURL, expiresAt) => {
    render(
      <NativePaymentDialog
        session={{
          identity: nativePaymentIdentity(),
          order: {
            ...order,
            checkout_url: checkoutURL,
            action_expires_at: expiresAt,
          },
        }}
        onClose={vi.fn()}
      />
    )
    expect(screen.queryByTitle('Scan to pay')).not.toBeInTheDocument()
    expect(
      screen.queryByRole('link', { name: 'Continue payment in Alipay' })
    ).not.toBeInTheDocument()
    await waitFor(() => expect(api.get).toHaveBeenCalledOnce())
  }
)

test('a scanned local launch submits only the verified order ticket once and clears the fragment', async () => {
  const submit = vi
    .spyOn(HTMLFormElement.prototype, 'submit')
    .mockImplementation(() => {})
  vi.stubGlobal(
    'fetch',
    vi.fn().mockResolvedValue({
      ok: true,
      json: async () => ({ success: true, data: order }),
    })
  )
  window.history.replaceState(
    {},
    '',
    '/app/payment#ticket=fixture-browser-ticket&launch=1'
  )
  render(<PaymentView />)
  await waitFor(() => expect(submit).toHaveBeenCalledOnce())
  const form = submit.mock.instances[0] as HTMLFormElement
  expect(form).toHaveAttribute('action', '/app/payment/continue')
  expect(form).toHaveAttribute('method', 'post')
  expect(form.querySelector('input[name="ticket"]')).toHaveValue(order.ticket)
  expect(window.location.hash).toBe('')
  expect(screen.queryByTitle('Scan to pay')).not.toBeInTheDocument()
})

test.each(['success', 'expired'])(
  'a scanned %s order never launches payment',
  async (status) => {
    const submit = vi
      .spyOn(HTMLFormElement.prototype, 'submit')
      .mockImplementation(() => {})
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue({
        ok: true,
        json: async () => ({ success: true, data: { ...order, status } }),
      })
    )
    window.history.replaceState(
      {},
      '',
      '/app/payment#ticket=fixture-browser-ticket&launch=1'
    )
    render(<PaymentView />)
    await screen.findByRole('heading', {
      level: 1,
      name: status === 'success' ? 'Payment confirmed' : 'Continue payment',
    })
    expect(submit).not.toHaveBeenCalled()
    if (status === 'success') {
      expect(document.querySelector('form')).toBeNull()
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    }
  }
)
