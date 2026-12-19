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
import { memo, useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { TableCell, TableRow } from '@/components/ui/table'
import {
  formatRealMultiplier,
  formatDisplayMultiplier,
  getRealMultiplier,
  isUSDPriceModel,
} from '@/features/home/lib/real-multiplier'
import { toIntlLocale } from '@/i18n/languages'
import { cn } from '@/lib/utils'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { useBillingTime } from '../hooks/use-billing-time'
import { getDisplayGroupRatio, withListPricing } from '../lib/model-helpers'
import {
  getTokenPrices,
  type TokenPriceOptions,
  type TokenPrices,
} from '../lib/token-prices'
import type { PricingModel } from '../types'
import { ModelNameCell } from './model-name-cell'
import { ModelPriceCell } from './model-price-cell'
import { getPricingColumnClassName } from './pricing-columns'

function TokenPriceCells(props: {
  group: 'paid' | 'list'
  prices: TokenPrices
}) {
  const { t } = useTranslation()
  // The list price is the reference figure: smaller and muted.
  const textProps =
    props.group === 'list'
      ? ({
          'data-table-text': 'secondary',
          className: 'text-muted-foreground tabular-nums',
        } as const)
      : { className: 'tabular-nums' }
  const missing = <span className='text-muted-foreground'>—</span>

  return (
    <>
      <TableCell
        data-column-id={`${props.group}_input`}
        className={getPricingColumnClassName(`${props.group}_input`, 'cell')}
      >
        <span {...textProps}>{props.prices.input ?? missing}</span>
      </TableCell>
      <TableCell
        data-column-id={`${props.group}_output`}
        className={getPricingColumnClassName(`${props.group}_output`, 'cell')}
      >
        <span {...textProps}>{props.prices.output ?? missing}</span>
      </TableCell>
      <TableCell
        data-column-id={`${props.group}_cache`}
        className={getPricingColumnClassName(`${props.group}_cache`, 'cell')}
      >
        <span {...textProps}>
          {props.prices.cacheRead && (
            <span className='sr-only'>{t('Cache Read')} </span>
          )}
          {props.prices.cacheRead ?? missing}
          {props.prices.cacheWrite && (
            <>
              <span className='text-muted-foreground'> / </span>
              <span className='sr-only'>{t('Cache Write')} </span>
              {props.prices.cacheWrite}
            </>
          )}
        </span>
      </TableCell>
    </>
  )
}

export interface PricingTableRowProps {
  model: PricingModel
  options: Omit<TokenPriceOptions, 'now'>
  onModelClick: (modelName: string) => void
}

export const PricingTableRow = memo(function PricingTableRow(
  props: PricingTableRowProps
) {
  const { t, i18n } = useTranslation()
  // The price formatter reads the display currency from the store; subscribing
  // here redraws the row when it changes.
  useSystemConfigStore((state) => state.config.currency)
  const billingTime = useBillingTime(props.model.billing_expr)
  const listModel = useMemo(() => withListPricing(props.model), [props.model])
  const priceOptions = {
    ...props.options,
    now: billingTime === undefined ? undefined : new Date(billingTime),
  }
  const paid = getTokenPrices(props.model, priceOptions)
  const listOptions = {
    ...priceOptions,
    officialUSD: isUSDPriceModel(props.model),
  }
  const list = getTokenPrices(listModel, listOptions)
  const multiplier = getDisplayGroupRatio(
    props.model,
    props.options.selectedGroup
  )
  const realMultiplier = getRealMultiplier(props.model, multiplier)

  const priceNotes: string[] = []
  if (paid?.isTimePricing) priceNotes.push(t('Current period price'))
  if (paid && paid.tierCount > 1) {
    priceNotes.push(t('{{count}} tiers', { count: paid.tierCount }))
  }

  return (
    <TableRow
      className='cursor-pointer'
      onClick={() => props.onModelClick(props.model.model_name)}
    >
      <TableCell
        data-column-id='model'
        className={cn('max-w-0', getPricingColumnClassName('model', 'cell'))}
      >
        <ModelNameCell model={props.model} priceNotes={priceNotes} />
      </TableCell>
      {paid ? (
        <TokenPriceCells group='paid' prices={paid} />
      ) : (
        <TableCell
          colSpan={3}
          data-column-id='paid_input'
          className={getPricingColumnClassName('paid_input', 'cell')}
        >
          <ModelPriceCell model={props.model} options={props.options} />
        </TableCell>
      )}
      {list ? (
        <TokenPriceCells group='list' prices={list} />
      ) : (
        <TableCell
          colSpan={3}
          data-column-id='list_input'
          className={cn(
            'text-muted-foreground',
            getPricingColumnClassName('list_input', 'cell')
          )}
        >
          <ModelPriceCell
            model={listModel}
            options={listOptions}
            showExpression={false}
          />
        </TableCell>
      )}
      <TableCell
        data-column-id='multiplier'
        className={cn(
          'tabular-nums',
          getPricingColumnClassName('multiplier', 'cell')
        )}
      >
        {formatDisplayMultiplier(
          props.model,
          multiplier,
          toIntlLocale(i18n.resolvedLanguage || i18n.language)
        )}
      </TableCell>
      {props.options.priceRate === 1 && (
        <TableCell
          data-column-id='real_multiplier'
          className={cn(
            'tabular-nums',
            getPricingColumnClassName('real_multiplier', 'cell'),
            realMultiplier < 1 && 'text-primary font-medium'
          )}
        >
          {formatRealMultiplier(
            realMultiplier,
            toIntlLocale(i18n.resolvedLanguage || i18n.language)
          )}
        </TableCell>
      )}
    </TableRow>
  )
})
