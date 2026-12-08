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
import { cleanup, render, screen, within } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'

import type { UsageShare } from '../../../lib/usage'
import { ModelDistributionCard } from '../model-distribution-card'
import { ProviderBreakdownCard } from '../provider-breakdown-card'

afterEach(cleanup)

const MODELS: UsageShare[] = [
  { label: 'alpha-large', tokens: 7500, quota: 0, requests: 12, share: 0.75 },
  { label: '', tokens: 2500, quota: 0, requests: 3, share: 0.25 },
]

describe('ModelDistributionCard', () => {
  it('lists each model with its requests, tokens and share, and names the gathered row', () => {
    render(
      <ModelDistributionCard
        models={MODELS}
        rangeLabel='Last 24 hours'
        loading={false}
      />
    )

    const [, first, rest] = screen.getAllByRole('row')
    expect(within(first).getByText('alpha-large')).toBeTruthy()
    expect(within(first).getByText('12')).toBeTruthy()
    expect(within(first).getByText('75%')).toBeTruthy()
    expect(within(rest).getByText('Other models')).toBeTruthy()
    expect(within(rest).getByText('25%')).toBeTruthy()
  })

  it('says there is no usage instead of drawing an empty table', () => {
    render(
      <ModelDistributionCard
        models={[]}
        rangeLabel='Last 24 hours'
        loading={false}
      />
    )

    expect(screen.getByText('No usage in this period yet.')).toBeTruthy()
    expect(screen.queryByRole('table')).toBeNull()
  })

  it('shows neither rows nor the empty message while usage is loading', () => {
    render(
      <ModelDistributionCard models={[]} rangeLabel='Last 24 hours' loading />
    )

    expect(screen.queryByText('No usage in this period yet.')).toBeNull()
    expect(screen.queryByRole('table')).toBeNull()
  })
})

describe('ProviderBreakdownCard', () => {
  it('lists providers with their share and names usage outside any provider', () => {
    render(
      <ProviderBreakdownCard
        providers={[
          { label: 'Alpha', tokens: 600, quota: 0, requests: 6, share: 0.6 },
          { label: '', tokens: 400, quota: 0, requests: 4, share: 0.4 },
        ]}
        icons={new Map()}
        rangeLabel='Last 7 days'
      />
    )

    const [alpha, other] = screen.getAllByRole('listitem')
    expect(within(alpha).getByText('Alpha')).toBeTruthy()
    expect(within(alpha).getByText(/60%/)).toBeTruthy()
    expect(within(other).getByText('Other')).toBeTruthy()
    expect(within(other).getByText(/40%/)).toBeTruthy()
  })
})
