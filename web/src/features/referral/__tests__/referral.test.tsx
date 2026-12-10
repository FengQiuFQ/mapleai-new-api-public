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
import { cleanup, render, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { Referral } from '../index'

type Account = {
  aff_count: number
  aff_quota: number
  aff_history_quota: number
}

const QUOTA_PER_UNIT = 500000

function mockServer(account: Account, complianceConfirmed = true) {
  vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
    if (url === '/api/user/self') {
      return {
        data: {
          success: true,
          data: { id: 1, username: 'alice', quota: 0, ...account },
        },
      }
    }
    if (url === '/api/user/aff') {
      return { data: { success: true, data: 'MAPLE7' } }
    }
    if (url === '/api/user/topup/info') {
      return {
        data: {
          success: true,
          data: { payment_compliance_confirmed: complianceConfirmed },
        },
      }
    }
    throw new Error(`Unexpected GET ${url}`)
  })
}

function renderPage(status: Record<string, unknown> = {}) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  client.setQueryData(['status'], status)
  return render(
    <QueryClientProvider client={client}>
      <Referral />
    </QueryClientProvider>
  )
}

beforeEach(() => {
  useSystemConfigStore.setState((state) => ({
    config: {
      ...state.config,
      currency: { ...state.config.currency, quotaPerUnit: QUOTA_PER_UNIT },
    },
  }))
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

describe('referral page', () => {
  it('shows the configured paid top-up rebate and excludes bonus credits', async () => {
    mockServer({ aff_count: 2, aff_quota: 0, aff_history_quota: 0 })
    renderPage({ referral_rebate_rate_percent: 3, quota_for_inviter: 0 })

    expect(await screen.findByText('Top-up rebate rate')).toBeVisible()
    expect(screen.getByText('3%')).toBeVisible()
    const steps = screen.getByRole('list')
    expect(
      within(steps).getByText('Earn 3% of invited users’ actual paid top-ups.')
    ).toBeVisible()
    expect(
      within(steps).getByText(/Bonus credits do not count; refunds reverse/)
    ).toBeVisible()
    expect(
      within(steps).queryByText(/Each linked account adds/)
    ).not.toBeInTheDocument()
  })

  it('keeps a configured registration reward alongside the top-up rebate', async () => {
    mockServer({ aff_count: 0, aff_quota: 0, aff_history_quota: 0 })
    renderPage({
      referral_rebate_rate_percent: 3,
      quota_for_inviter: QUOTA_PER_UNIT,
    })

    const steps = await screen.findByRole('list')
    expect(within(steps).getByText(/Earn 3%/)).toBeVisible()
    expect(within(steps).getByText(/Each linked account adds/)).toBeVisible()
  })

  it('shows the invite code and link, each with its own copy button', async () => {
    mockServer({ aff_count: 3, aff_quota: 0, aff_history_quota: 0 })
    renderPage()

    expect(await screen.findByText('MAPLE7')).toBeVisible()
    expect(screen.getByRole('textbox', { name: 'Invite link' })).toHaveValue(
      `${window.location.origin}/sign-up?aff=MAPLE7`
    )
    expect(
      screen.getByRole('button', { name: 'Copy invite code' })
    ).toBeVisible()
    expect(
      screen.getByRole('button', { name: 'Copy invite link' })
    ).toBeVisible()
  })

  it('lists the reward the site pays per invite when it is set', async () => {
    mockServer({ aff_count: 0, aff_quota: 0, aff_history_quota: 0 })
    renderPage({ quota_for_inviter: QUOTA_PER_UNIT, quota_for_invitee: 0 })

    const steps = await screen.findByRole('list')
    expect(within(steps).getAllByRole('listitem')).toHaveLength(4)
    expect(within(steps).getByText(/Each linked account adds/)).toBeVisible()
  })

  it('transfer stays off while the rewards are below the minimum', async () => {
    mockServer({
      aff_count: 1,
      aff_quota: QUOTA_PER_UNIT / 2,
      aff_history_quota: 0,
    })
    renderPage()

    expect(await screen.findByText('Nothing to transfer yet.')).toBeVisible()
    expect(
      screen.getByRole('button', { name: 'Transfer to Balance' })
    ).toBeDisabled()
  })

  it('transfer opens once the rewards reach the minimum', async () => {
    mockServer({
      aff_count: 2,
      aff_quota: QUOTA_PER_UNIT * 2,
      aff_history_quota: QUOTA_PER_UNIT * 2,
    })
    renderPage()

    expect(
      await screen.findByText('Move affiliate rewards to your main balance')
    ).toBeVisible()
    expect(
      screen.getByRole('button', { name: 'Transfer to Balance' })
    ).toBeEnabled()
  })

  it('transfer stays off until the administrator confirms the compliance terms', async () => {
    mockServer(
      { aff_count: 2, aff_quota: QUOTA_PER_UNIT * 2, aff_history_quota: 0 },
      false
    )
    renderPage()

    expect(
      await screen.findByText(/disabled until the administrator confirms/)
    ).toBeVisible()
    expect(
      screen.getByRole('button', { name: 'Transfer to Balance' })
    ).toBeDisabled()
  })
})
