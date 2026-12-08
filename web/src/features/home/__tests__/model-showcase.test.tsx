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
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState, type ReactNode } from 'react'
import { expect, it } from 'vitest'

import type { PricingModel, PricingVendor } from '@/features/pricing/types'

import { MapleModelShowcase } from '../maple/model-showcase'

const vendors: PricingVendor[] = [
  { id: 1, name: 'Acme' },
  { id: 2, name: 'Birch' },
]

function model(
  name: string,
  vendor: string,
  groupRatio: Record<string, number> = {}
): PricingModel {
  return {
    id: 1,
    model_name: name,
    vendor_name: vendor,
    quota_type: 0,
    model_ratio: 1,
    completion_ratio: 2,
    enable_groups: ['default'],
    group_ratio: groupRatio,
  }
}

async function renderShowcase(models: PricingModel[], priceRate = 1) {
  return renderInRouter(() => (
    <MapleModelShowcase
      models={models}
      vendors={vendors}
      orderedByDemand
      priceRate={priceRate}
      usdExchangeRate={1}
      siteName='Maple'
    />
  ))
}

async function renderInRouter(Page: () => ReactNode) {
  const router = createRouter({
    routeTree: createRootRoute({ component: Page }),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  await router.load()
  return render(<RouterProvider router={router} />)
}

/** The showcase fed by a catalogue that can be swapped, as a refetch would. */
function RepricedShowcase(props: {
  before: PricingModel[]
  after: PricingModel[]
}) {
  const [models, setModels] = useState(props.before)
  return (
    <>
      <button type='button' onClick={() => setModels(props.after)}>
        Load new prices
      </button>
      <MapleModelShowcase
        models={models}
        vendors={vendors}
        orderedByDemand
        priceRate={1}
        usdExchangeRate={1}
        siteName='Maple'
      />
    </>
  )
}

/** The last cell of a model's row: the real multiplier when it is shown. */
function lastCell(modelName: string): string {
  const row = screen.getByRole('row', { name: new RegExp(modelName) })
  return within(row).getAllByRole('cell').at(-1)?.textContent ?? ''
}

/** Model names linked from the price table, in display order. */
function listedModels(): string[] {
  const table = screen.getByRole('table')
  return within(table)
    .getAllByRole('link')
    .map((link) => link.textContent ?? '')
}

it('renders nothing while the catalogue is empty', async () => {
  const view = await renderShowcase([])

  expect(view.container.querySelector('section')).toBeNull()
})

it('shows at most eight models and links to the full catalogue', async () => {
  const models = Array.from({ length: 10 }, (_, index) =>
    model(`model-${index + 1}`, 'Acme')
  )
  await renderShowcase(models)

  expect(listedModels()).toHaveLength(8)
  expect(listedModels()[0]).toBe('model-1')
  expect(
    screen.getByRole('link', { name: 'See all 10 models' })
  ).toHaveAttribute('href', '/pricing')
})

it('narrows the table to one vendor from its tab', async () => {
  const user = userEvent.setup()
  await renderShowcase([
    model('acme-1', 'Acme'),
    model('birch-1', 'Birch'),
    model('acme-2', 'Acme'),
  ])

  await user.click(screen.getByRole('tab', { name: 'Birch' }))

  expect(listedModels()).toEqual(['birch-1'])
})

it('leaves out the list price columns when no key pays less than list', async () => {
  await renderShowcase([model('acme-1', 'Acme', { default: 1 })])

  expect(
    screen.queryByRole('columnheader', { name: 'List price' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('columnheader', { name: 'Multiplier' })
  ).not.toBeInTheDocument()
})

it('shows the list price and multiplier when a group pays less than list', async () => {
  await renderShowcase([model('acme-1', 'Acme', { default: 0.5 })])

  expect(
    screen.getByRole('columnheader', { name: 'List price' })
  ).toBeInTheDocument()
  expect(
    screen.getByRole('columnheader', { name: 'Multiplier' })
  ).toBeInTheDocument()
})

it('keeps a yuan-priced model’s multiplier as its real multiplier at par', async () => {
  await renderShowcase([model('acme-1', 'Acme', { default: 0.3 })])

  expect(
    screen.getByRole('columnheader', { name: 'Real multiplier' })
  ).toBeInTheDocument()
  expect(lastCell('acme-1')).toBe('0.3x')
})

it('divides a dollar-priced model’s multiplier by the exchange rate at par', async () => {
  await renderShowcase([model('gpt-x', 'OpenAI', { default: 0.05 })])

  const row = screen.getByRole('row', { name: /gpt-x/ })
  expect(within(row).getByText('0.05x')).toBeInTheDocument()
  expect(lastCell('gpt-x')).toBe('0.00735x')
  expect(screen.getByText(/÷ 6\.8/)).toBeInTheDocument()
})

it('recomputes the real multiplier when the group multiplier changes', async () => {
  const user = userEvent.setup()
  await renderInRouter(() => (
    <RepricedShowcase
      before={[model('gpt-x', 'OpenAI', { default: 0.05 })]}
      after={[model('gpt-x', 'OpenAI', { default: 0.1 })]}
    />
  ))
  expect(lastCell('gpt-x')).toBe('0.00735x')

  await user.click(screen.getByRole('button', { name: 'Load new prices' }))

  expect(lastCell('gpt-x')).toBe('0.0147x')
})

it('shows only the multiplier when credit is not sold at par', async () => {
  await renderShowcase([model('acme-1', 'Acme', { default: 0.5 })], 7)

  expect(
    screen.queryByRole('columnheader', { name: 'Real multiplier' })
  ).not.toBeInTheDocument()
  expect(lastCell('acme-1')).toBe('0.5x')
})
