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

test('browser payment QR contains only the local launch page; no gateway creation or external material', async () => {
  render(
    <NativePaymentDialog
      session={{ identity: nativePaymentIdentity(), order }}
      onClose={vi.fn()}
    />
  )
  const svg = screen.getByTitle('Scan to pay').closest('svg')
  const qr = new URL(svg?.getAttribute('data-value') || '')
  expect(qr.origin).toBe(window.location.origin)
  expect(qr.pathname).toBe('/app/payment')
  expect(qr.search).toBe('')
  expect(new URLSearchParams(qr.hash.slice(1)).get('ticket')).toBe(order.ticket)
  expect(new URLSearchParams(qr.hash.slice(1)).get('launch')).toBe('1')
  const button = screen.getByRole('button', {
    name: 'Continue payment in Alipay',
  })
  expect(button.closest('form')).toHaveAttribute(
    'action',
    '/app/payment/continue'
  )
  expect(api.post).not.toHaveBeenCalled()
  expect(document.body.innerHTML).not.toContain('/api/pay/submit')
  expect(document.querySelector('iframe, img[src]')).toBeNull()
  await waitFor(() => expect(api.get).toHaveBeenCalledOnce())
})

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
    await screen.findByRole('heading', { level: 1, name: 'Continue payment' })
    expect(submit).not.toHaveBeenCalled()
  }
)
