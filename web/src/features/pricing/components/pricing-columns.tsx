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
import type { ColumnDef } from '@tanstack/react-table'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { cn } from '@/lib/utils'

import type { PricingModel } from '../types'
import type { ModelPriceCellOptions } from './model-price-cell'

// ----------------------------------------------------------------------------
// Pricing Table Columns
// ----------------------------------------------------------------------------

export type PricingColumnsOptions = ModelPriceCellOptions

const PAID_COLUMNS = new Set([
  'paid',
  'paid_input',
  'paid_output',
  'paid_cache',
])
const COLUMN_GROUP_TITLES = new Set(['paid', 'list'])
const COLUMN_GROUP_STARTS = new Set([
  'paid',
  'paid_input',
  'list',
  'list_input',
  'multiplier',
  'real_multiplier',
])

/**
 * Classes of a column's header and body cells: the price paid is set apart by
 * a vendor tint, column groups by a hairline.
 */
export function getPricingColumnClassName(
  columnId: string,
  kind: 'header' | 'cell'
): string {
  return cn(
    kind === 'header' && 'text-muted-foreground h-9 whitespace-normal',
    PAID_COLUMNS.has(columnId) && 'pricing-paid-column',
    COLUMN_GROUP_STARTS.has(columnId) && 'border-l',
    COLUMN_GROUP_TITLES.has(columnId) && 'border-b',
    columnId === 'model' && 'pl-4',
    (columnId === 'multiplier' || columnId === 'real_multiplier') &&
      'pr-4 text-right'
  )
}

/**
 * Header structure of the price table. The body cells are drawn per row,
 * because a model that is not billed by tokens merges a column group.
 */
export function usePricingColumns(
  options: PricingColumnsOptions = {}
): ColumnDef<PricingModel>[] {
  const { t } = useTranslation()
  const tokenUnit = options.tokenUnit
  const showRealMultiplier = (options.priceRate ?? 1) === 1

  return useMemo(() => {
    const unitLabel =
      tokenUnit === 'K' ? t('Per 1K tokens') : t('Per 1M tokens')
    const priceColumns = (group: 'paid' | 'list') => [
      { id: `${group}_input`, header: t('Input'), size: 88 },
      { id: `${group}_output`, header: t('Output'), size: 88 },
      { id: `${group}_cache`, header: t('Cache (read / write)'), size: 144 },
    ]

    return [
      { id: 'model', header: t('Model'), size: 320 },
      {
        id: 'paid',
        header: () => (
          <div className='pricing-paid-title flex flex-wrap items-baseline gap-x-2 gap-y-0.5'>
            <span>{t('Price you pay')}</span>
            <span data-table-text='secondary'>{unitLabel}</span>
          </div>
        ),
        columns: priceColumns('paid'),
      },
      {
        id: 'list',
        header: () => (
          <div className='flex flex-wrap items-baseline gap-x-2 gap-y-0.5'>
            <span>{t('List price')}</span>
            <span data-table-text='secondary'>{unitLabel}</span>
          </div>
        ),
        columns: priceColumns('list'),
      },
      { id: 'multiplier', header: t('Multiplier'), size: 100 },
      ...(showRealMultiplier
        ? [{ id: 'real_multiplier', header: t('Real multiplier'), size: 116 }]
        : []),
    ]
  }, [t, tokenUnit, showRealMultiplier])
}
