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
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { Wallet } from '../index'
import type { TopupInfo, TopupRecord } from '../types'

const user = {
  id: 1,
  username: 'alice',
  quota: 5_000_000,
  used_quota: 1_000_000,
  request_count: 12,
  aff_quota: 0,
  aff_history_quota: 0,
  aff_count: 0,
  group: 'default',
}

const baseTopupInfo: TopupInfo = {
  enable_online_topup: true,
  enable_stripe_topup: false,
  pay_methods: [{ name: 'Card', type: 'stripe', min_topup: 1 }],
  min_topup: 1,
  stripe_min_topup: 1,
  amount_options: [30, 60],
  discount: {},
  enable_redemption: true,
}

const order: TopupRecord = {
  id: 7,
  user_id: 1,
  amount: 10,
  money: 10,
  trade_no: 'order-7',
  payment_method: 'stripe',
  create_time: 1_700_000_000,
  status: 'pending',
}

type PageData = {
  topupInfo?: Partial<TopupInfo>
  orders?: TopupRecord[]
  affiliateCode?: string
  plans?: unknown[]
  topupLogs?: { id: number; content: string; created_at: number }[]
}

function mockApi(data: PageData = {}) {
  vi.spyOn(api, 'post').mockResolvedValue({
    data: { message: 'success', data: '10.00' },
  })
  return vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
    if (url === '/api/user/self') {
      return { data: { success: true, data: user } }
    }
    if (url === '/api/user/topup/info') {
      return {
        data: { success: true, data: { ...baseTopupInfo, ...data.topupInfo } },
      }
    }
    if (url === '/api/user/aff') {
      return { data: { success: true, data: data.affiliateCode ?? '' } }
    }
    if (url.startsWith('/api/user/topup/self?')) {
      const items = data.orders ?? []
      return { data: { success: true, data: { items, total: items.length } } }
    }
    if (url === '/api/subscription/plans') {
      return { data: { success: true, data: data.plans ?? [] } }
    }
    if (url === '/api/subscription/self') {
      return {
        data: {
          success: true,
          data: {
            billing_preference: 'wallet_first',
            subscriptions: [],
            all_subscriptions: [],
          },
        },
      }
    }
    if (url.startsWith('/api/log/self?')) {
      const items = (data.topupLogs ?? []).map((log) => ({ type: 1, ...log }))
      return { data: { success: true, data: { items, total: items.length } } }
    }
    throw new Error(`Unexpected GET ${url}`)
  })
}

function renderWallet(props: { initialShowHistory?: boolean } = {}) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  client.setQueryData(['status'], { price: 1 })
  return render(
    <QueryClientProvider client={client}>
      <Wallet {...props} />
    </QueryClientProvider>
  )
}

function methodButton(name: RegExp) {
  return within(
    screen.getByRole('group', { name: 'Top-up methods' })
  ).queryByRole('button', { name })
}

beforeEach(() => {
  vi.stubGlobal('localStorage', {
    getItem: () => null,
    setItem: () => undefined,
    removeItem: () => undefined,
  })
})

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe('balance card', () => {
  it('shows the balance once with the total used beside it', async () => {
    mockApi()
    renderWallet()
    const card = screen.getByRole('region', { name: 'Balance' })
    expect(await within(card).findByText('$10')).toBeVisible()
    expect(within(card).getByText('Total Usage $2')).toBeVisible()
    expect(screen.getAllByText('$10')).toHaveLength(1)
  })
})

describe('top-up methods', () => {
  it('a site with every method on offers online payment and redemption, with no form open', async () => {
    mockApi()
    renderWallet()
    await screen.findByRole('group', { name: 'Top-up methods' })
    expect(methodButton(/Online payment/)).toHaveAttribute(
      'aria-expanded',
      'false'
    )
    expect(methodButton(/Redemption Code/)).toHaveAttribute(
      'aria-expanded',
      'false'
    )
    expect(screen.queryByLabelText('Custom Amount')).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Redemption Code')).not.toBeInTheDocument()
  })

  it('a site with redemption codes switched off does not offer them', async () => {
    mockApi({ topupInfo: { enable_redemption: false } })
    renderWallet()
    await screen.findByRole('group', { name: 'Top-up methods' })
    expect(methodButton(/Online payment/)).toBeVisible()
    expect(methodButton(/Redemption Code/)).not.toBeInTheDocument()
  })

  it('a site without online payment does not offer it', async () => {
    mockApi({ topupInfo: { enable_online_topup: false, pay_methods: [] } })
    renderWallet()
    await screen.findByRole('group', { name: 'Top-up methods' })
    expect(methodButton(/Online payment/)).not.toBeInTheDocument()
    expect(methodButton(/Redemption Code/)).toBeVisible()
  })

  it('a site with no plan on sale does not offer subscription plans', async () => {
    mockApi()
    renderWallet()
    await screen.findByRole('group', { name: 'Top-up methods' })
    await waitFor(() =>
      expect(api.get).toHaveBeenCalledWith('/api/subscription/self')
    )
    expect(methodButton(/Subscription Plans/)).not.toBeInTheDocument()
    expect(
      screen.queryByRole('heading', { name: 'Subscription Plans' })
    ).not.toBeInTheDocument()
  })

  it('a site with every method off says so instead of listing methods', async () => {
    mockApi({
      topupInfo: {
        enable_online_topup: false,
        pay_methods: [],
        enable_redemption: false,
      },
    })
    renderWallet()
    expect(
      await screen.findByText(
        'No payment methods available. Please contact administrator.'
      )
    ).toBeVisible()
    expect(
      screen.queryByRole('group', { name: 'Top-up methods' })
    ).not.toBeInTheDocument()
  })

  it('choosing online payment opens its form, and choosing redemption swaps it', async () => {
    const actor = userEvent.setup()
    mockApi()
    renderWallet()
    await screen.findByRole('group', { name: 'Top-up methods' })

    await actor.click(methodButton(/Online payment/) as HTMLElement)
    expect(methodButton(/Online payment/)).toHaveAttribute(
      'aria-expanded',
      'true'
    )
    expect(screen.getByLabelText('Custom Amount')).toBeVisible()
    expect(screen.getByRole('button', { name: /^30 / })).toHaveAttribute(
      'aria-pressed',
      'true'
    )
    expect(screen.getByRole('button', { name: 'Card' })).toBeVisible()

    await actor.click(methodButton(/Redemption Code/) as HTMLElement)
    expect(methodButton(/Online payment/)).toHaveAttribute(
      'aria-expanded',
      'false'
    )
    expect(methodButton(/Redemption Code/)).toHaveAttribute(
      'aria-expanded',
      'true'
    )
    expect(screen.getByLabelText('Redemption Code')).toBeVisible()
    expect(screen.queryByLabelText('Custom Amount')).not.toBeInTheDocument()
  })

  it('choosing the open method again closes its form', async () => {
    const actor = userEvent.setup()
    mockApi()
    renderWallet()
    await screen.findByRole('group', { name: 'Top-up methods' })
    await actor.click(methodButton(/Redemption Code/) as HTMLElement)
    await actor.click(methodButton(/Redemption Code/) as HTMLElement)
    expect(screen.queryByLabelText('Redemption Code')).not.toBeInTheDocument()
    expect(methodButton(/Redemption Code/)).toHaveAttribute(
      'aria-expanded',
      'false'
    )
  })

  it('prices the first configured preset instead of the minimum top-up', async () => {
    mockApi()
    renderWallet()
    await waitFor(() =>
      expect(api.post).toHaveBeenCalledWith(
        '/api/user/stripe/amount',
        { amount: 30 },
        expect.anything()
      )
    )
    expect(
      vi
        .mocked(api.post)
        .mock.calls.some(
          ([, body]) => (body as { amount?: number })?.amount === 1
        )
    ).toBe(false)
  })

  it('without configured presets creates no fallback amounts and disables payment', async () => {
    const actor = userEvent.setup()
    mockApi({ topupInfo: { amount_options: [] } })
    renderWallet()
    await screen.findByRole('group', { name: 'Top-up methods' })
    await actor.click(methodButton(/Online payment/) as HTMLElement)
    expect(screen.getByLabelText('Custom Amount')).toBeVisible()
    expect(screen.queryAllByRole('button', { pressed: false })).toHaveLength(0)
    expect(screen.getByRole('button', { name: /^Card/ })).toBeDisabled()
    expect(api.post).not.toHaveBeenCalled()
  })

  it('selecting another configured preset changes the quoted amount without custom entry', async () => {
    const actor = userEvent.setup()
    mockApi()
    renderWallet()
    await screen.findByRole('group', { name: 'Top-up methods' })
    await actor.click(methodButton(/Online payment/) as HTMLElement)
    const second = screen.getByRole('button', { name: /^60 / })
    await actor.click(second)
    expect(second).toHaveAttribute('aria-pressed', 'true')
    await waitFor(() =>
      expect(api.post).toHaveBeenCalledWith(
        '/api/user/stripe/amount',
        { amount: 60 },
        expect.anything()
      )
    )
    expect(screen.getByRole('spinbutton')).toHaveValue(null)
  })

  it('allows a whole-unit custom amount up to ten without a configured preset', async () => {
    const actor = userEvent.setup()
    mockApi({ topupInfo: { amount_options: [] } })
    renderWallet()
    await screen.findByRole('group', { name: 'Top-up methods' })
    await actor.click(methodButton(/Online payment/) as HTMLElement)
    const input = screen.getByLabelText('Custom Amount')
    expect(input).toHaveAttribute('min', '1')
    expect(input).toHaveAttribute('max', '10')
    await actor.type(input, '10')
    await waitFor(() =>
      expect(api.post).toHaveBeenCalledWith(
        '/api/user/stripe/amount',
        { amount: 10 },
        expect.anything()
      )
    )
    expect(input).toHaveValue(10)
    expect(screen.getByRole('button', { name: /^Card/ })).toBeEnabled()
  })

  it('uses the server custom range above ten and hides custom entry when disabled', async () => {
    const actor = userEvent.setup()
    mockApi({
      topupInfo: {
        custom_amount_enabled: true,
        custom_amount_min: 5,
        custom_amount_max: 120,
      },
    })
    renderWallet()
    await screen.findByRole('group', { name: 'Top-up methods' })
    await actor.click(methodButton(/Online payment/) as HTMLElement)
    const input = screen.getByLabelText('Custom Amount')
    expect(input).toHaveAttribute('min', '5')
    expect(input).toHaveAttribute('max', '120')
    await actor.type(input, '119')
    expect(input).not.toHaveAttribute('aria-invalid', 'true')
    expect(screen.getByRole('button', { name: /^Card/ })).toBeEnabled()
    await actor.clear(input)
    await actor.type(input, '121')
    expect(input).toHaveAttribute('aria-invalid', 'true')
    expect(screen.getByRole('button', { name: /^Card/ })).toBeDisabled()
  })

  it('keeps presets available when the server disables custom amounts', async () => {
    const actor = userEvent.setup()
    mockApi({
      topupInfo: { custom_amount_enabled: false, custom_amount_max: 120 },
    })
    renderWallet()
    await screen.findByRole('group', { name: 'Top-up methods' })
    await actor.click(methodButton(/Online payment/) as HTMLElement)
    expect(screen.queryByLabelText('Custom Amount')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: /^60 / })).toBeEnabled()
  })

  it('keeps invalid custom input visible, disables payment and does not quote it', async () => {
    const actor = userEvent.setup()
    mockApi()
    renderWallet()
    await screen.findByRole('group', { name: 'Top-up methods' })
    await actor.click(methodButton(/Online payment/) as HTMLElement)
    const input = screen.getByLabelText('Custom Amount')
    await waitFor(() => expect(api.post).toHaveBeenCalled())
    vi.mocked(api.post).mockClear()
    await actor.type(input, '30')
    expect(input).toHaveValue(30)
    expect(input).toHaveAttribute('aria-invalid', 'true')
    expect(screen.getByRole('button', { name: /^Card/ })).toBeDisabled()
    expect(screen.getByRole('button', { name: /^30 / })).toHaveAttribute(
      'aria-pressed',
      'false'
    )
    expect(
      vi
        .mocked(api.post)
        .mock.calls.some(
          ([, body]) => (body as { amount?: number })?.amount === 30
        )
    ).toBe(false)
    await actor.clear(input)
    expect(input).toHaveValue(null)
    expect(screen.getByRole('button', { name: /^Card/ })).toBeDisabled()
    await actor.type(input, '1.5')
    expect(input).toHaveValue(1.5)
    expect(input).toHaveAttribute('aria-invalid', 'true')
    expect(screen.getByRole('button', { name: /^Card/ })).toBeDisabled()
    expect(
      vi
        .mocked(api.post)
        .mock.calls.some(
          ([, body]) => (body as { amount?: number })?.amount === 1.5
        )
    ).toBe(false)
  })

  it('redeeming a code sends the typed code once', async () => {
    const actor = userEvent.setup()
    mockApi()
    renderWallet()
    await screen.findByRole('group', { name: 'Top-up methods' })
    await actor.click(methodButton(/Redemption Code/) as HTMLElement)
    await actor.type(screen.getByLabelText('Redemption Code'), 'CODE-1')
    vi.mocked(api.post).mockClear()
    await actor.click(screen.getByRole('button', { name: 'Redeem' }))
    await waitFor(() =>
      expect(api.post).toHaveBeenCalledWith('/api/user/topup', {
        key: 'CODE-1',
      })
    )
    expect(api.post).toHaveBeenCalledTimes(1)
  })
})

describe('recent top-ups under the redemption form', () => {
  it('lists at most five of the latest top-up log lines', async () => {
    const actor = userEvent.setup()
    const topupLogs = [1, 2, 3, 4, 5, 6].map((id) => ({
      id,
      content: `Top-up ${id}`,
      created_at: 1_700_000_000 + id,
    }))
    mockApi({ topupLogs })
    renderWallet()
    await screen.findByRole('group', { name: 'Top-up methods' })
    await actor.click(methodButton(/Redemption Code/) as HTMLElement)
    const list = await screen.findByRole('list', { name: 'Recent top-ups' })
    expect(within(list).getAllByRole('listitem')).toHaveLength(5)
    expect(within(list).getByText('Top-up 1')).toBeVisible()
    expect(within(list).queryByText('Top-up 6')).not.toBeInTheDocument()
  })

  it('an account with no top-up log shows no list and no placeholder', async () => {
    const actor = userEvent.setup()
    mockApi()
    renderWallet()
    await screen.findByRole('group', { name: 'Top-up methods' })
    await actor.click(methodButton(/Redemption Code/) as HTMLElement)
    await waitFor(() =>
      expect(api.get).toHaveBeenCalledWith(
        expect.stringMatching(/^\/api\/log\/self\?/),
        { signal: undefined }
      )
    )
    expect(screen.queryByText('Recent top-ups')).not.toBeInTheDocument()
  })
})

describe('temporarily hidden top-up history', () => {
  it('keeps stored orders out of the wallet and does not request them', async () => {
    mockApi({ orders: [order] })
    renderWallet()
    await screen.findByRole('group', { name: 'Top-up methods' })
    expect(
      screen.queryByRole('region', { name: 'Top-up history' })
    ).not.toBeInTheDocument()
    expect(screen.queryByText('order-7')).not.toBeInTheDocument()
    expect(api.get).not.toHaveBeenCalledWith(
      expect.stringMatching(/^\/api\/user\/topup\/self\?/)
    )
  })

  it('accepts a payment return without revealing or focusing hidden history', async () => {
    mockApi({ orders: [order] })
    renderWallet({ initialShowHistory: true })
    await screen.findByRole('group', { name: 'Top-up methods' })
    expect(
      screen.queryByRole('region', { name: 'Top-up history' })
    ).not.toBeInTheDocument()
    expect(document.activeElement).toBe(document.body)
  })
})

describe('referral rewards', () => {
  it('the billing page leaves referral rewards to their own page', async () => {
    mockApi({ affiliateCode: 'abc' })
    renderWallet()

    await screen.findByRole('group', { name: 'Top-up methods' })
    expect(
      screen.queryByRole('region', { name: 'Referral Program' })
    ).not.toBeInTheDocument()
    expect(api.get).not.toHaveBeenCalledWith('/api/user/aff')
  })
})
