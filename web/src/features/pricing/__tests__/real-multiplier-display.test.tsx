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
import { act, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18next from 'i18next'
import { afterEach, expect, it, vi } from 'vitest'

import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import { GroupCard } from '../components/group-card'
import { PricingFilterBar } from '../components/pricing-filter-bar'
import { PricingTable } from '../components/pricing-table'
import type { PricingModel } from '../types'

const models: PricingModel[] = [
  {
    id: 1,
    model_name: 'overseas-model',
    vendor_name: 'OpenAI',
    quota_type: 0,
    model_ratio: 1,
    completion_ratio: 2,
    enable_groups: ['standard', 'premium'],
    group_ratio: { standard: 0.068, premium: 0.68 },
  },
  {
    id: 2,
    model_name: 'domestic-model',
    vendor_name: 'DeepSeek',
    quota_type: 0,
    model_ratio: 1,
    completion_ratio: 2,
    enable_groups: ['standard'],
    group_ratio: { standard: 0.3 },
  },
]

afterEach(async () => {
  useSystemConfigStore.setState(useSystemConfigStore.getInitialState(), true)
  await i18next.changeLanguage('en')
})

it('keeps the selected group and filter multipliers aligned with English overseas prices', async () => {
  useSystemConfigStore
    .getState()
    .setConfig({
      currency: { ...DEFAULT_CURRENCY_CONFIG, englishUsdDisplayEnabled: true },
    })
  render(
    <>
      <GroupCard group='Overseas route' ratio={0.068} platform='openai' />
      <PricingFilterBar
        search=''
        onSearchChange={vi.fn()}
        group='all'
        groups={['overseas', 'domestic']}
        groupRatios={{ overseas: 0.068, domestic: 0.3 }}
        groupInfo={{
          overseas: { platform: 'openai' },
          domestic: { platform: 'deepseek' },
        }}
        onGroupChange={vi.fn()}
        sortBy='name'
        onSortChange={vi.fn()}
        tokenUnit='M'
        onTokenUnitChange={vi.fn()}
      />
    </>
  )
  expect(
    within(screen.getByRole('region', { name: 'Overseas route' })).getByText(
      '0.01x'
    )
  ).toBeVisible()
  await userEvent.setup().click(screen.getByRole('combobox', { name: 'Group' }))
  expect(
    await screen.findByRole('option', { name: /overseas/ })
  ).toHaveTextContent('0.01x')
  expect(screen.getByRole('option', { name: /domestic/ })).toHaveTextContent(
    '0.3x'
  )
})

it('converts English overseas paid prices and multipliers without converting the official USD price twice', async () => {
  useSystemConfigStore.getState().setConfig({
    currency: { ...DEFAULT_CURRENCY_CONFIG, englishUsdDisplayEnabled: true },
  })
  render(
    <PricingTable
      models={[models[0]]}
      selectedGroup='standard'
      priceRate={1}
      emptyContent='No models available'
      onModelClick={vi.fn()}
    />
  )
  const row = screen.getByRole('row', { name: /overseas-model/ })
  expect(row.querySelector('[data-column-id="paid_input"]')).toHaveTextContent(
    '$0.02'
  )
  expect(row.querySelector('[data-column-id="list_input"]')).toHaveTextContent(
    '$2'
  )
  expect(row.querySelector('[data-column-id="multiplier"]')).toHaveTextContent(
    '0.01x'
  )
  expect(
    row.querySelector('[data-column-id="real_multiplier"]')
  ).toHaveTextContent('0.01x')
  await act(async () => {
    await i18next.changeLanguage('zhCN')
  })
  expect(row.querySelector('[data-column-id="multiplier"]')).toHaveTextContent(
    '0.068x'
  )
})

it('shows the home-page real multiplier beside each model without changing the configured multiplier', () => {
  render(
    <PricingTable
      models={models}
      priceRate={1}
      emptyContent='No models available'
      onModelClick={vi.fn()}
    />
  )
  expect(
    screen.getByRole('columnheader', { name: 'Real multiplier' })
  ).toBeVisible()
  const overseas = within(screen.getByRole('row', { name: /overseas-model/ }))
  expect(overseas.getByRole('cell', { name: '0.068x' })).toBeVisible()
  expect(overseas.getByRole('cell', { name: '0.01x' })).toBeVisible()
  const domestic = within(screen.getByRole('row', { name: /domestic-model/ }))
  expect(domestic.getAllByRole('cell', { name: '0.3x' })).toHaveLength(2)
})

it('updates the real multiplier with the selected group and retains the details action', async () => {
  const user = userEvent.setup()
  const onModelClick = vi.fn()
  const props = {
    models: [models[0]],
    emptyContent: 'No models available',
    onModelClick,
  }
  const view = render(<PricingTable {...props} selectedGroup='standard' />)
  expect(screen.getByRole('cell', { name: '0.01x' })).toBeVisible()
  view.rerender(<PricingTable {...props} selectedGroup='premium' />)
  expect(screen.getByRole('cell', { name: '0.1x' })).toBeVisible()
  expect(screen.queryByRole('cell', { name: '0.01x' })).not.toBeInTheDocument()
  await user.click(screen.getByRole('cell', { name: '0.1x' }))
  expect(onModelClick).toHaveBeenCalledWith('overseas-model')
})

it('preserves a configured free group as a zero real multiplier', () => {
  render(
    <PricingTable
      models={[{ ...models[0], group_ratio: { standard: 0 } }]}
      selectedGroup='standard'
      emptyContent='No models available'
      onModelClick={vi.fn()}
    />
  )
  expect(
    screen.getByRole('columnheader', { name: 'Real multiplier' })
  ).toBeVisible()
  expect(screen.getAllByRole('cell', { name: '0x' })).toHaveLength(2)
})

it('hides the par-top-up real multiplier when the top-up price changes, as on the home page', () => {
  render(
    <PricingTable
      models={models}
      priceRate={2}
      emptyContent='No models available'
      onModelClick={vi.fn()}
    />
  )
  expect(
    screen.queryByRole('columnheader', { name: 'Real multiplier' })
  ).not.toBeInTheDocument()
  expect(screen.getByRole('cell', { name: '0.068x' })).toBeVisible()
})

it('keeps small real multipliers precise and responds to language changes', async () => {
  render(
    <PricingTable
      models={[{ ...models[0], group_ratio: { standard: 0.05 } }]}
      selectedGroup='standard'
      emptyContent='No models available'
      onModelClick={vi.fn()}
    />
  )
  expect(screen.getByRole('cell', { name: '0.00735x' })).toBeVisible()
  await act(async () => {
    await i18next.changeLanguage('fr')
  })
  expect(screen.getByRole('cell', { name: '0,00735x' })).toBeVisible()
})
