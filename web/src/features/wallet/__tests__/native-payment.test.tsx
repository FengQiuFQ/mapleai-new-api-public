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
import {
  act,
  render,
  renderHook,
  screen,
  waitFor,
} from '@testing-library/react'
import { beforeEach, afterEach, describe, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { NativePaymentDialog } from '../components/dialogs/native-payment-dialog'
import { usePayment } from '../hooks/use-payment'
import { nativePaymentIdentity, isNativePaymentQR } from '../lib/native-payment'
import { PaymentView } from '../payment-view'
import type { NativePaymentOrder } from '../types'

vi.mock('@/lib/api', () => ({
  api: { get: vi.fn(), post: vi.fn() },
}))

const order: NativePaymentOrder = {
  order_id: 'site-order-41',
  kind: 'topup',
  amount: '2.00',
  currency: 'CNY',
  payment_method: 'alipay',
  status: 'pending',
  qr_code: 'https://qr.alipay.com/native-order',
}

let previousAuth = useAuthStore.getState().auth
beforeEach(() => {
  previousAuth = useAuthStore.getState().auth
  useAuthStore.setState({
    auth: {
      ...previousAuth,
      user: { id: 41, username: 'fixture', role: 1, subsite_id: 0 },
      session: null,
    },
  })
  vi.mocked(api.get).mockResolvedValue({ data: { success: true, data: order } })
})
afterEach(() => {
  useAuthStore.setState({ auth: previousAuth })
  vi.clearAllMocks()
  vi.unstubAllGlobals()
  window.history.replaceState({}, '', '/')
})

describe('native QR checkout', () => {
  test.each([
    ['wxpay', 'Continue payment in WeChat'],
    ['alipay', 'Continue payment in Alipay'],
  ])(
    '%s approval is an explicit local POST, not a QR or external link',
    async (method, label) => {
      const redirectOrder = {
        ...order,
        payment_method: method,
        qr_code: undefined,
        action: 'redirect' as const,
        action_expires_at: Math.floor(Date.now() / 1000) + 300,
        ticket: 'fixture-order-ticket',
      }
      vi.mocked(api.get).mockResolvedValue({
        data: { success: true, data: redirectOrder },
      })
      render(
        <NativePaymentDialog
          session={{ identity: nativePaymentIdentity(), order: redirectOrder }}
          onClose={vi.fn()}
        />
      )
      const button = await screen.findByRole('button', {
        name: label,
      })
      const form = button.closest('form')
      expect(form).toHaveAttribute('method', 'post')
      expect(form).toHaveAttribute('action', '/app/payment/continue')
      expect(form).toHaveAttribute('target', '_blank')
      expect(form).toHaveAttribute('rel', 'noopener')
      expect(form?.querySelector('input[name="ticket"]')).toHaveValue(
        'fixture-order-ticket'
      )
      expect(screen.queryByTitle('Scan to pay')).not.toBeInTheDocument()
      expect(screen.queryByRole('link')).not.toBeInTheDocument()
      expect(api.post).not.toHaveBeenCalled()
      expect(document.querySelector('iframe, img[src]')).toBeNull()
    }
  )

  test('USDT shows the exact transfer amount, TRC20 address, local QR and a separate CNY order amount', async () => {
    const transfer = {
      amount: '3.050001',
      network: 'TRC20' as const,
      address: `T${'1'.repeat(33)}`,
      expires_at: Math.floor(Date.now() / 1000) + 900,
    }
    const usdtOrder = {
      ...order,
      amount: '20.00',
      payment_method: 'usdt',
      qr_code: undefined,
      usdt: transfer,
    }
    vi.mocked(api.get).mockResolvedValue({
      data: { success: true, data: usdtOrder },
    })
    render(
      <NativePaymentDialog
        session={{ identity: nativePaymentIdentity(), order: usdtOrder }}
        onClose={vi.fn()}
      />
    )
    expect(screen.getByTitle('Deposit address QR code')).toBeInTheDocument()
    expect(screen.getByText('20 CNY')).toBeInTheDocument()
    expect(screen.getAllByText('3.050001 USDT')).toHaveLength(2)
    expect(screen.getByText(transfer.address)).toBeInTheDocument()
    expect(screen.getByText('TRC20')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Copy address' })).toBeEnabled()
    expect(
      screen.getByRole('button', { name: 'Copy payment amount' })
    ).toBeEnabled()
    await waitFor(() => expect(api.get).toHaveBeenCalledOnce())
    expect(document.querySelector('form, iframe, img[src]')).toBeNull()
    expect(document.querySelector('a[href^="http"]')).toBeNull()
  })

  test('expired USDT instructions hide the address and QR without claiming a paid order', async () => {
    const usdtOrder = {
      ...order,
      payment_method: 'usdt',
      qr_code: undefined,
      usdt: {
        amount: '3.05',
        network: 'TRC20' as const,
        address: `T${'1'.repeat(33)}`,
        expires_at: Math.floor(Date.now() / 1000) - 1,
      },
    }
    vi.mocked(api.get).mockResolvedValue({
      data: { success: true, data: usdtOrder },
    })
    const paid = vi.fn()
    render(
      <NativePaymentDialog
        session={{ identity: nativePaymentIdentity(), order: usdtOrder }}
        onClose={vi.fn()}
        onPaid={paid}
      />
    )
    expect(screen.getByText('Payment link has expired')).toBeInTheDocument()
    expect(
      screen.queryByTitle('Deposit address QR code')
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Copy address' })
    ).not.toBeInTheDocument()
    await waitFor(() => expect(api.get).toHaveBeenCalledOnce())
    expect(paid).not.toHaveBeenCalled()
  })

  test('USDT creation stays on the existing backend payment endpoint with the exact method key', async () => {
    vi.mocked(api.post).mockResolvedValue({
      data: { success: true, data: { ...order, payment_method: 'usdt' } },
    })
    const hook = renderHook(() => usePayment())
    await act(async () => {
      expect(await hook.result.current.processPayment(20, 'usdt')).toBe(true)
    })
    expect(api.post).toHaveBeenCalledWith(
      '/api/user/pay',
      { amount: 20, payment_method: 'usdt' },
      expect.any(Object)
    )
    expect(hook.result.current.nativePayment?.order.payment_method).toBe('usdt')
  })

  test.each([
    undefined,
    {
      amount: '0',
      network: 'TRC20' as const,
      address: `T${'1'.repeat(33)}`,
      expires_at: Math.floor(Date.now() / 1000) + 900,
    },
  ])(
    'USDT without valid transfer instructions never becomes a scan checkout',
    (usdt) => {
      render(
        <NativePaymentDialog
          session={{
            identity: nativePaymentIdentity(),
            order: {
              ...order,
              payment_method: 'usdt',
              qr_code: undefined,
              usdt,
            },
          }}
          onClose={vi.fn()}
        />
      )
      expect(
        screen.getByRole('dialog', { name: 'Crypto payment' })
      ).toHaveAccessibleDescription('Failed to start payment')
      expect(screen.queryByText('Waiting for payment')).not.toBeInTheDocument()
      expect(
        screen.queryByText('QR code is not available for this order')
      ).not.toBeInTheDocument()
      expect(screen.queryByTitle('Scan to pay')).not.toBeInTheDocument()
      expect(
        screen.queryByTitle('Deposit address QR code')
      ).not.toBeInTheDocument()
      expect(document.querySelector('form')).toBeNull()
    }
  )

  test('the signed USDT payment page identifies a crypto transfer instead of scan payment', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue({
        ok: true,
        json: async () => ({
          success: true,
          data: { ...order, payment_method: 'usdt', qr_code: undefined },
        }),
      })
    )
    window.history.replaceState(
      {},
      '',
      '/app/payment#ticket=fixture-usdt-ticket'
    )
    render(<PaymentView />)
    await screen.findByRole('heading', {
      level: 1,
      name: 'Crypto payment',
      hidden: true,
    })
    expect(
      screen.queryByRole('heading', { name: 'Scan to pay', hidden: true })
    ).not.toBeInTheDocument()
  })

  test('an expired redirect instruction never offers continuation or recreates an order', async () => {
    render(
      <NativePaymentDialog
        session={{
          identity: nativePaymentIdentity(),
          order: {
            ...order,
            payment_method: 'wxpay',
            qr_code: undefined,
            action: 'redirect',
            action_expires_at: Math.floor(Date.now() / 1000) - 1,
            ticket: 'expired-order-ticket',
          },
        }}
        onClose={vi.fn()}
      />
    )
    await screen.findByText('Payment link has expired')
    expect(document.querySelector('form')).toBeNull()
    expect(api.post).not.toHaveBeenCalled()
  })

  test('accepts wallet-owned WeChat scan URLs and rejects gateway redirects in QR content', () => {
    for (const value of [
      'https://wxaurl.cn/native-order',
      'https://wxmpurl.cn/pay/native-order',
      'weixin://dl/business/?t=Native_123',
      'https://wxp.tenpay.com/f2f?t=Native_123',
    ]) {
      expect(isNativePaymentQR('wxpay', value)).toBe(true)
    }
    for (const value of [
      'https://wxaurl.cn/native?redirect=https://gateway.example',
      'weixin://dl/business/?t=https%3A%2F%2Fgateway.example',
      'https://qr.alipay.com/gateway.example/../native-order',
    ]) {
      expect(
        isNativePaymentQR(value.includes('alipay') ? 'alipay' : 'wxpay', value)
      ).toBe(false)
    }
  })

  test('legacy client bridge reads one signed order locally and aborts when it leaves', async () => {
    const fetcher = vi.fn().mockResolvedValue({
      ok: true,
      json: async () => ({ success: true, data: order }),
    })
    vi.stubGlobal('fetch', fetcher)
    window.history.replaceState(
      {},
      '',
      '/app/payment#ticket=fixture-signed-ticket'
    )
    const view = render(<PaymentView />)
    await screen.findByTitle('Scan to pay')
    await waitFor(() => expect(fetcher).toHaveBeenCalledTimes(2))
    expect(window.location.hash).toBe('')
    for (const [url, options] of fetcher.mock.calls) {
      expect(url).toBe('/api/payment/view')
      expect(options.credentials).toBe('omit')
      expect(JSON.parse(options.body)).toEqual({
        ticket: 'fixture-signed-ticket',
      })
    }
    const signals = fetcher.mock.calls.map(
      ([, options]) => options.signal as AbortSignal
    )
    view.unmount()
    expect(signals.every((signal) => signal.aborted)).toBe(true)
  })

  test('completion query alone never claims a successful payment or reads another order', () => {
    const fetcher = vi.fn()
    vi.stubGlobal('fetch', fetcher)
    window.history.replaceState(
      {},
      '',
      '/app/payment-done?trade_no=other-order&status=success'
    )
    render(<PaymentView />)
    expect(
      screen.getByText('Check payment status in your account')
    ).toBeInTheDocument()
    expect(screen.queryByText('Payment confirmed')).not.toBeInTheDocument()
    expect(fetcher).not.toHaveBeenCalled()
  })

  test('signed payment return confirms the persisted result without another redirect', async () => {
    const fetcher = vi.fn().mockResolvedValue({
      ok: true,
      json: async () => ({
        success: true,
        data: { ...order, status: 'success' },
      }),
    })
    vi.stubGlobal('fetch', fetcher)
    window.history.replaceState(
      {},
      '',
      '/app/payment-done?trade_no=ignored#ticket=fixture-return-ticket'
    )
    render(<PaymentView />)
    await screen.findByRole('heading', { name: 'Payment confirmed' })
    expect(window.location.pathname).toBe('/app/payment-done')
    expect(window.location.hash).toBe('')
    expect(
      screen.queryByText('Check payment status in your account')
    ).toBeNull()
    expect(fetcher).toHaveBeenCalledTimes(1)
  })

  test('automatic order status polling stops after fifteen minutes', async () => {
    vi.useFakeTimers()
    try {
      render(
        <NativePaymentDialog
          session={{ identity: nativePaymentIdentity(), order }}
          onClose={vi.fn()}
        />
      )
      await act(async () => vi.advanceTimersByTimeAsync(16 * 60 * 1000))
      const calls = vi.mocked(api.get).mock.calls.length
      expect(calls).toBeLessThanOrEqual(301)
      await act(async () => vi.advanceTimersByTimeAsync(60 * 1000))
      expect(api.get).toHaveBeenCalledTimes(calls)
      expect(
        screen.getByText('Payment status could not be refreshed')
      ).toBeInTheDocument()
    } finally {
      vi.useRealTimers()
    }
  })
  test('renders a local QR and keeps the order pending until a paid receipt', async () => {
    const onPaid = vi.fn()
    render(
      <NativePaymentDialog
        session={{ identity: nativePaymentIdentity(), order }}
        onClose={vi.fn()}
        onPaid={onPaid}
      />
    )
    expect(screen.getByTitle('Scan to pay')).toBeInTheDocument()
    expect(screen.getByText('Waiting for payment')).toBeInTheDocument()
    expect(screen.getByText('2 CNY')).toBeInTheDocument()
    await waitFor(() => expect(api.get).toHaveBeenCalledOnce())
    expect(api.get).toHaveBeenCalledWith(
      '/api/user/epay/orders/site-order-41',
      expect.objectContaining({
        params: { kind: 'topup' },
        signal: expect.any(AbortSignal),
      })
    )
    expect(onPaid).not.toHaveBeenCalled()
    expect(screen.queryByRole('link')).not.toBeInTheDocument()
    expect(document.querySelector('form, iframe, img[src]')).toBeNull()
  })

  test('shows paid only after the local order endpoint confirms success', async () => {
    vi.mocked(api.get).mockResolvedValue({
      data: { success: true, data: { ...order, status: 'success' } },
    })
    const onPaid = vi.fn()
    render(
      <NativePaymentDialog
        session={{ identity: nativePaymentIdentity(), order }}
        onClose={vi.fn()}
        onPaid={onPaid}
      />
    )
    await screen.findByText('Payment confirmed')
    expect(onPaid).toHaveBeenCalledOnce()
    expect(screen.queryByTitle('Scan to pay')).not.toBeInTheDocument()
  })

  test('account change aborts the read and isolates a late paid result', async () => {
    let finish: (value: unknown) => void = () => {}
    vi.mocked(api.get).mockImplementation(
      () =>
        new Promise((resolve) => {
          finish = resolve
        })
    )
    const onPaid = vi.fn()
    render(
      <NativePaymentDialog
        session={{ identity: nativePaymentIdentity(), order }}
        onClose={vi.fn()}
        onPaid={onPaid}
      />
    )
    await waitFor(() => expect(api.get).toHaveBeenCalledOnce())
    const config = vi.mocked(api.get).mock.calls[0][1] as {
      signal: AbortSignal
    }
    act(() =>
      useAuthStore.setState({
        auth: {
          ...useAuthStore.getState().auth,
          user: { id: 42, username: 'other', role: 1, subsite_id: 0 },
        },
      })
    )
    expect(config.signal.aborted).toBe(true)
    await act(async () =>
      finish({ data: { success: true, data: { ...order, status: 'success' } } })
    )
    expect(onPaid).not.toHaveBeenCalled()
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  test('leaving the dialog aborts its pending order read', async () => {
    vi.mocked(api.get).mockImplementation(() => new Promise(() => {}))
    const view = render(
      <NativePaymentDialog
        session={{ identity: nativePaymentIdentity(), order }}
        onClose={vi.fn()}
      />
    )
    await waitFor(() => expect(api.get).toHaveBeenCalledOnce())
    const config = vi.mocked(api.get).mock.calls[0][1] as {
      signal: AbortSignal
    }
    view.unmount()
    expect(config.signal.aborted).toBe(true)
  })

  test('a private checkout URL is never encoded or loaded as a QR resource', async () => {
    render(
      <NativePaymentDialog
        session={{
          identity: nativePaymentIdentity(),
          order: {
            ...order,
            qr_code: 'https://private-gateway.example/checkout',
          },
        }}
        onClose={vi.fn()}
      />
    )
    await screen.findByText('QR code is not available for this order')
    expect(screen.queryByTitle('Scan to pay')).not.toBeInTheDocument()
    expect(document.body.innerHTML).not.toContain('private-gateway.example')
  })

  test('an unresolved create does not open a waiting checkout or report success and never replays creation', async () => {
    vi.mocked(api.post).mockResolvedValue({
      data: {
        success: false,
        code: 'payment_creation_unresolved',
        message: 'error',
        data: 'Failed to start payment',
        order: { ...order, qr_code: undefined },
      },
    })
    const hook = renderHook(() => usePayment())
    await act(async () => {
      expect(await hook.result.current.processPayment(2, 'alipay')).toBe(false)
    })
    expect(api.post).toHaveBeenCalledOnce()
    expect(hook.result.current.nativePayment).toBeNull()
    expect(document.querySelector('form')).toBeNull()
  })
})
