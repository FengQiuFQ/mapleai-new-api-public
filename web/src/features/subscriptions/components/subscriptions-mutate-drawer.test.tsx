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
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { expect, it, vi } from 'vitest'

import { updatePlan } from '../api'
import { subscriptionPlanSchema } from '../types'
import { SubscriptionsMutateDrawer } from './subscriptions-mutate-drawer'

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, options?: { currency?: string }) =>
      key.replace('{{currency}}', options?.currency || 'USD'),
  }),
}))
vi.mock('./subscriptions-provider', () => ({
  useSubscriptions: () => ({ triggerRefresh: vi.fn() }),
}))
vi.mock('../api', () => ({
  updatePlan: vi.fn(async () => ({ success: true })),
  createPlan: vi.fn(async () => ({ success: true })),
  getGroups: vi.fn(async () => ({ success: true, data: ['research'] })),
  getUserGroups: vi.fn(async () => ({
    success: true,
    data: ['default', 'Partner'],
  })),
  createWaffoPancakeSubscriptionProduct: vi.fn(),
  listWaffoPancakeSubscriptionProductOptions: vi.fn(async () => ({
    message: 'success',
    data: { products: [] },
  })),
}))

it('submits window edits through the actual subscription drawer and retains the other limits', async () => {
  render(
    <SubscriptionsMutateDrawer
      open
      onOpenChange={vi.fn()}
      currentRow={{
        plan: subscriptionPlanSchema.parse({
          id: 4,
          title: 'Purchased offer',
          price_amount: 10,
          duration_unit: 'month',
          duration_value: 1,
          quota_reset_period: 'never',
          enabled: true,
          sort_order: 0,
          max_purchase_per_user: 0,
          total_amount: 5000000,
          group_name: 'research',
          daily_limit: 1000000,
          weekly_limit: 4000000,
          monthly_limit: 12000000,
          daily_reset_mode: 'anchored_24h',
          window_timezone: 'Asia/Shanghai',
        }),
      }}
    />
  )
  const daily = await screen.findByLabelText(/Daily limit/)
  fireEvent.change(daily, { target: { value: '0.00000000001' } })
  fireEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await screen.findByText(
    'Enter an amount that represents at least one quota unit, or zero for no limit'
  )
  expect(updatePlan).not.toHaveBeenCalled()
  fireEvent.change(daily, { target: { value: '2.5' } })
  fireEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() => expect(updatePlan).toHaveBeenCalledOnce())
  expect(updatePlan).toHaveBeenCalledWith(4, {
    plan: expect.objectContaining({
      group_name: 'research',
      daily_limit: 1250000,
      weekly_limit: 4000000,
      monthly_limit: 12000000,
      daily_reset_mode: 'anchored_24h',
      window_timezone: 'Asia/Shanghai',
    }),
  })
})
