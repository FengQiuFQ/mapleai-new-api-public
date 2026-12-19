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
import { Link } from '@tanstack/react-router'
import { memo, useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { TableCell, TableRow } from '@/components/ui/table'
import { ModelPriceCell } from '@/features/pricing/components/model-price-cell'
import { useBillingTime } from '@/features/pricing/hooks/use-billing-time'
import {
  getDisplayGroupRatio,
  withListPricing,
} from '@/features/pricing/lib/model-helpers'
import {
  getTokenPrices,
  type TokenPriceOptions,
} from '@/features/pricing/lib/token-prices'
import type { PricingModel } from '@/features/pricing/types'
import { toIntlLocale } from '@/i18n/languages'
import { getLobeIcon } from '@/lib/lobe-icon'
import { cn } from '@/lib/utils'
import { useSystemConfigStore } from '@/stores/system-config-store'

import {
  formatRealMultiplier,
  formatDisplayMultiplier,
  getRealMultiplier,
  isUSDPriceModel,
} from '../lib/real-multiplier'

type ModelShowcaseRowProps = {
  model: PricingModel
  options: Omit<TokenPriceOptions, 'now'>
  /** Whether the table carries the list price and multiplier columns. */
  showListPrice: boolean
  /**
   * Whether the table ends with the real multiplier, worked out against the
   * official price after the exchange rate (only when credit is sold at par).
   */
  showRealMultiplier: boolean
}

/** Price columns shrink to their figures; the model name takes the rest. */
const PRICE_CELL =
  'hidden w-px px-4 text-right whitespace-nowrap sm:table-cell lg:px-6'

/**
 * One model of the landing page's price list, priced the way the Model Square
 * prices it: what a key pays at its best group, next to the list price.
 */
export const ModelShowcaseRow = memo(function ModelShowcaseRow(
  props: ModelShowcaseRowProps
) {
  const { t, i18n } = useTranslation()
  // The price formatter reads the display currency from the store; subscribing
  // here redraws the row when it changes.
  useSystemConfigStore((state) => state.config.currency)
  const model = props.model
  const billingTime = useBillingTime(model.billing_expr)
  const listModel = useMemo(() => withListPricing(model), [model])
  const priceOptions = {
    ...props.options,
    now: billingTime === undefined ? undefined : new Date(billingTime),
  }
  const paid = getTokenPrices(model, priceOptions)
  const list = getTokenPrices(listModel, {
    ...priceOptions,
    officialUSD: isUSDPriceModel(model),
  })
  const multiplier = getDisplayGroupRatio(model)
  const realMultiplier = getRealMultiplier(model, multiplier)
  // With the real multiplier shown, the exchange rate counts too: a
  // dollar-priced model at 1x still costs less than its official price.
  const belowList = (props.showRealMultiplier ? realMultiplier : multiplier) < 1
  const iconKey = model.icon || model.vendor_icon

  const facts: string[] = []
  if (model.vendor_name) facts.push(model.vendor_name)
  if (paid?.isTimePricing) facts.push(t('Current period price'))
  if (paid && paid.tierCount > 1) {
    facts.push(t('{{count}} tiers', { count: paid.tierCount }))
  }

  return (
    <TableRow>
      <TableCell className='max-w-0 py-3 pr-3 pl-4 sm:pl-5'>
        <div className='flex min-w-0 items-center gap-3'>
          {iconKey && (
            <span aria-hidden='true' className='text-muted-foreground shrink-0'>
              {getLobeIcon(iconKey, 18)}
            </span>
          )}
          <div className='min-w-0 flex-1'>
            <Link
              to='/pricing/$modelId'
              params={{ modelId: model.model_name }}
              title={model.model_name}
              className='block truncate underline-offset-4 hover:underline'
            >
              {model.model_name}
            </Link>
            {facts.length > 0 && (
              <p
                data-table-text='secondary'
                className='text-muted-foreground hidden truncate sm:block'
              >
                {facts.join(' · ')}
              </p>
            )}
            {/* Narrow screens have no room for price columns. */}
            <div
              data-table-text='secondary'
              className='text-muted-foreground mt-0.5 sm:hidden'
            >
              {paid ? (
                <p className='truncate'>
                  {t('Input')} {paid.input ?? '—'} · {t('Output')}{' '}
                  {paid.output ?? '—'}
                </p>
              ) : (
                <ModelPriceCell model={model} options={props.options} />
              )}
            </div>
          </div>
        </div>
      </TableCell>

      {paid ? (
        <>
          <TableCell className={PRICE_CELL}>
            {paid.input ?? <span className='text-muted-foreground'>—</span>}
          </TableCell>
          <TableCell
            className={cn(PRICE_CELL, !props.showListPrice && 'sm:pr-5')}
          >
            {paid.output ?? <span className='text-muted-foreground'>—</span>}
          </TableCell>
        </>
      ) : (
        <TableCell
          colSpan={2}
          className='hidden px-4 whitespace-normal sm:table-cell lg:px-6'
        >
          <ModelPriceCell model={model} options={props.options} />
        </TableCell>
      )}

      {props.showListPrice && (
        <>
          <TableCell
            data-table-text='secondary'
            className='text-muted-foreground hidden w-px px-4 text-right whitespace-nowrap md:table-cell lg:px-6'
          >
            {list ? (
              <span
                className={cn(
                  belowList && 'decoration-muted-foreground/50 line-through'
                )}
              >
                <span className='sr-only'>{t('Input')} </span>
                {list.input ?? '—'}
                <span aria-hidden='true'> / </span>
                <span className='sr-only'>{t('Output')} </span>
                {list.output ?? '—'}
              </span>
            ) : (
              '—'
            )}
          </TableCell>
          <TableCell
            className={cn(
              'w-px py-3 pr-4 pl-4 text-right whitespace-nowrap lg:pl-6',
              props.showRealMultiplier
                ? 'text-muted-foreground hidden md:table-cell lg:pr-6'
                : 'sm:pr-5'
            )}
          >
            {formatDisplayMultiplier(
              model,
              multiplier,
              toIntlLocale(i18n.resolvedLanguage || i18n.language)
            )}
          </TableCell>
          {props.showRealMultiplier && (
            <TableCell
              className={cn(
                'w-px py-3 pr-4 pl-4 text-right whitespace-nowrap sm:pr-5 lg:pl-6',
                belowList ? 'text-primary font-medium' : 'text-muted-foreground'
              )}
            >
              {formatRealMultiplier(
                realMultiplier,
                toIntlLocale(i18n.resolvedLanguage || i18n.language)
              )}
            </TableCell>
          )}
        </>
      )}
    </TableRow>
  )
})
