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

import { PricingTable } from '../components/pricing-table'
import type { PricingModel } from '../types'

const model: PricingModel = {
  id: 1,
  model_name: 'claude-3-5-sonnet-20241022-with-an-extra-long-model-suffix',
  vendor_name: 'Anthropic',
  quota_type: 0,
  model_ratio: 1,
  completion_ratio: 2,
  enable_groups: ['default'],
  group_ratio: { default: 0.2 },
}

it('fits all price and multiplier columns in a 1216px desktop content area', () => {
  render(
    <PricingTable
      models={[model]}
      emptyContent='No models available'
      onModelClick={vi.fn()}
    />
  )

  const table = screen.getByRole('table')
  const minimumWidth = Number(table.style.minWidth.match(/(\d+)px/)?.[1])
  expect(minimumWidth).toBeGreaterThan(0)
  expect(minimumWidth).toBeLessThanOrEqual(1216)
  expect(screen.getByRole('columnheader', { name: 'Model' })).toHaveStyle({
    width: '320px',
  })
  expect(
    screen.getByRole('columnheader', { name: 'Real multiplier' })
  ).toBeVisible()
})

it('keeps a sticky header and both scroll directions in the same bounded viewport', () => {
  render(
    <PricingTable
      models={[model]}
      emptyContent='No models available'
      onModelClick={vi.fn()}
    />
  )

  const table = screen.getByRole('table')
  const viewport = table.closest('.overflow-auto')
  expect(viewport).not.toBeNull()
  expect(viewport).toHaveClass('max-h-[70dvh]', 'overscroll-x-contain')
  expect(table.querySelector('thead')).toHaveClass('sticky', 'top-0')
  expect(table.closest('[data-slot=table-container]')).toBeNull()
})

it('wraps the full long model identifier without ellipsis and keeps its copy control', () => {
  render(
    <PricingTable
      models={[model]}
      emptyContent='No models available'
      onModelClick={vi.fn()}
    />
  )

  const name = screen.getByRole('button', { name: model.model_name })
  expect(name).toHaveClass('whitespace-normal', 'text-left')
  expect(screen.getByText(model.model_name)).toHaveClass(
    '[overflow-wrap:anywhere]'
  )
  expect(screen.getByText(model.model_name)).not.toHaveClass('truncate')
  expect(screen.getByRole('button', { name: 'Copy model name' })).toBeVisible()
})

it('preserves the empty state without forcing a full-height blank table', () => {
  render(
    <PricingTable
      models={[]}
      emptyContent='No models available'
      onModelClick={vi.fn()}
    />
  )

  expect(screen.getByText('No models available')).toBeVisible()
  const viewport = screen.getByRole('table').closest('.overflow-auto')
  expect(viewport).not.toBeNull()
  expect(viewport).not.toHaveClass('h-[70dvh]')
})
