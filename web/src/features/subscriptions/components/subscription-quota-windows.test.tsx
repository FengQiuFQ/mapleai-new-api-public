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
import { render, screen } from '@testing-library/react'
import { expect, it, vi } from 'vitest'

import { SubscriptionQuotaWindows } from './subscription-quota-windows'

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))

it('shows the subscription snapshot counters, cadence and server reset time', () => {
  const reset = 1800000000
  const { container } = render(
    <SubscriptionQuotaWindows
      usage
      value={{
        group_name: 'frozen-research',
        daily_limit: 1000000,
        daily_used: 250000,
        weekly_limit: 4000000,
        weekly_used: 1000000,
        monthly_limit: 0,
        daily_reset_mode: 'anchored_24h',
        window_timezone: 'UTC',
        next_daily_reset_at: reset,
      }}
    />
  )
  expect(screen.getByText('Group: frozen-research')).toBeVisible()
  expect(container).toHaveTextContent('Daily:')
  expect(container).toHaveTextContent('7 days:')
  expect(container).not.toHaveTextContent('30 days:')
  expect(container).toHaveTextContent('Anchored 24 hours')
  expect(container).toHaveTextContent(new Date(reset * 1000).toLocaleString())
})

it('hides legacy empty policies and renders plan limits without pretending usage exists', () => {
  const { container, rerender } = render(
    <SubscriptionQuotaWindows value={{}} />
  )
  expect(container).toBeEmptyDOMElement()
  rerender(
    <SubscriptionQuotaWindows
      value={{
        daily_limit: 500000,
        daily_reset_mode: 'calendar',
        window_timezone: 'Asia/Shanghai',
      }}
    />
  )
  expect(container).toHaveTextContent('Calendar day')
  expect(container).toHaveTextContent('Asia/Shanghai')
  expect(container).not.toHaveTextContent('Next reset')
  expect(screen.getByText(/^Daily:/)).not.toHaveTextContent('/')
})
