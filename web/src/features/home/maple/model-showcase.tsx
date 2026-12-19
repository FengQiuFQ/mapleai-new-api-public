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
import { ArrowRight } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  Table,
  TableBody,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { VendorTabs } from '@/features/pricing/components/vendor-tabs'
import { DEFAULT_TOKEN_UNIT, FILTER_ALL } from '@/features/pricing/constants'
import { getDisplayGroupRatio } from '@/features/pricing/lib/model-helpers'
import type { PricingModel, PricingVendor } from '@/features/pricing/types'
import { toIntlLocale } from '@/i18n/languages'
import { getCurrencyLabel, isEnglishUSDDisplay } from '@/lib/currency'
import { formatNumber } from '@/lib/format'
import { cn } from '@/lib/utils'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { OFFICIAL_USD_CNY_RATE } from '../lib/real-multiplier'
import { ModelShowcaseRow } from './model-showcase-row'
import { LandingSection } from './section'

/** Rows shown at once: enough to compare, short enough to scan. */
const VISIBLE_MODELS = 8

type MapleModelShowcaseProps = {
  /** The catalogue, already in landing-page order. */
  models: readonly PricingModel[]
  vendors: readonly PricingVendor[]
  /** True when the order reflects how often each model is requested. */
  orderedByDemand: boolean
  priceRate: number
  usdExchangeRate: number
  siteName: string
}

/**
 * The live price list. Renders nothing while the catalogue is unavailable
 * (not loaded, empty, or hidden from visitors by the operator).
 */
export function MapleModelShowcase(props: MapleModelShowcaseProps) {
  const { t, i18n } = useTranslation()
  const [vendor, setVendor] = useState(FILTER_ALL)
  const currency = useSystemConfigStore((state) => state.config.currency)

  const vendorCount = useMemo(
    () =>
      new Set(props.models.map((model) => model.vendor_name).filter(Boolean))
        .size,
    [props.models]
  )
  // The list price only earns its columns when some key pays less than it.
  const showListPrice = useMemo(
    () => props.models.some((model) => getDisplayGroupRatio(model) < 1),
    [props.models]
  )
  // The real multiplier assumes ¥1 buys $1 of credit; at any other top-up price
  // the multiplier alone is shown.
  const showRealMultiplier = showListPrice && props.priceRate === 1
  const shown = useMemo(() => {
    const models =
      vendor === FILTER_ALL
        ? props.models
        : props.models.filter((model) => model.vendor_name === vendor)
    return models.slice(0, VISIBLE_MODELS)
  }, [props.models, vendor])
  // Stable across renders so the memoised rows only redraw when they must.
  const priceOptions = useMemo(
    () => ({
      tokenUnit: DEFAULT_TOKEN_UNIT,
      showRechargePrice: false,
      priceRate: props.priceRate,
      usdExchangeRate: props.usdExchangeRate,
    }),
    [props.priceRate, props.usdExchangeRate]
  )

  if (props.models.length === 0) return null

  const currencyLabel =
    currency.quotaDisplayType === 'TOKENS' ? 'USD' : getCurrencyLabel()
  const notes = [
    t('{{currency}} / {{unit}} tokens', {
      currency: currencyLabel,
      unit: '1M',
    }),
  ]
  if (props.orderedByDemand) notes.push(t('Most requested first'))

  let description = t(
    'Prices come live from the Model Square, per million tokens.'
  )
  if (showRealMultiplier && !isEnglishUSDDisplay()) {
    description = t(
      'Top up 1:1: ¥1 buys $1 of credit. What a {{name}} key pays sits beside the official price, and the last column is the real multiplier after the exchange rate.',
      { name: props.siteName }
    )
  } else if (showListPrice) {
    description = t(
      'Prices come live from the Model Square. What a {{name}} key pays sits beside the list price, so the saving is plain to see.',
      { name: props.siteName }
    )
  }
  const usdCnyRate = formatNumber(
    OFFICIAL_USD_CNY_RATE,
    toIntlLocale(i18n.resolvedLanguage || i18n.language)
  )

  return (
    <LandingSection
      eyebrow={t('Models & pricing')}
      title={t(
        '{{count}} models from {{vendors}} vendors, priced in the open',
        {
          count: props.models.length,
          vendors: vendorCount,
        }
      )}
      description={description}
      action={
        <Link
          to='/pricing'
          className='text-foreground group inline-flex items-center gap-1 text-sm font-medium'
        >
          {t('See all {{count}} models', { count: props.models.length })}
          <ArrowRight className='size-4 transition-transform group-hover:translate-x-0.5' />
        </Link>
      }
    >
      <VendorTabs
        vendors={[...props.vendors]}
        models={[...props.models]}
        value={vendor}
        onChange={setVendor}
      />

      <div className='bg-card mt-6 overflow-hidden rounded-xl border'>
        <Table>
          <TableHeader className='[&_th]:text-muted-foreground [&_th]:text-xs [&_th]:font-medium'>
            {showListPrice ? (
              <>
                <TableRow className='hover:bg-transparent'>
                  <TableHead rowSpan={2} className='pl-4 sm:pl-5'>
                    {t('Model')}
                  </TableHead>
                  <TableHead
                    colSpan={2}
                    className='hidden h-8 px-4 pt-2 text-center sm:table-cell lg:px-6'
                  >
                    {t('Price you pay')}
                  </TableHead>
                  <TableHead
                    rowSpan={2}
                    className='hidden px-4 text-right md:table-cell lg:px-6'
                  >
                    {t('List price')}
                  </TableHead>
                  <TableHead
                    rowSpan={2}
                    className={cn(
                      'pr-4 pl-4 text-right lg:pl-6',
                      showRealMultiplier
                        ? 'hidden md:table-cell lg:pr-6'
                        : 'sm:pr-5'
                    )}
                  >
                    {t('Multiplier')}
                  </TableHead>
                  {showRealMultiplier && (
                    <TableHead
                      rowSpan={2}
                      className='pr-4 pl-4 text-right sm:pr-5 lg:pl-6'
                    >
                      {t('Real multiplier')}
                    </TableHead>
                  )}
                </TableRow>
                <TableRow className='hidden hover:bg-transparent sm:table-row'>
                  <TableHead className='h-8 px-4 text-right lg:px-6'>
                    {t('Input')}
                  </TableHead>
                  <TableHead className='h-8 px-4 text-right lg:px-6'>
                    {t('Output')}
                  </TableHead>
                </TableRow>
              </>
            ) : (
              <TableRow className='hover:bg-transparent'>
                <TableHead className='pl-4 sm:pl-5'>{t('Model')}</TableHead>
                <TableHead className='hidden px-4 text-right sm:table-cell lg:px-6'>
                  {t('Input')}
                </TableHead>
                <TableHead className='hidden pr-4 pl-4 text-right sm:table-cell sm:pr-5 lg:pl-6'>
                  {t('Output')}
                </TableHead>
              </TableRow>
            )}
          </TableHeader>
          <TableBody className='[&>tr]:h-auto'>
            {shown.map((model) => (
              <ModelShowcaseRow
                key={model.model_name}
                model={model}
                options={priceOptions}
                showListPrice={showListPrice}
                showRealMultiplier={showRealMultiplier}
              />
            ))}
          </TableBody>
        </Table>
        {showRealMultiplier && !isEnglishUSDDisplay() && (
          <dl className='text-muted-foreground grid gap-x-10 gap-y-2 border-t px-4 py-3.5 text-xs leading-relaxed sm:px-5 md:grid-cols-2'>
            <div>
              <dt className='text-foreground font-medium'>
                {t('Overseas models')}
              </dt>
              <dd className='mt-0.5'>
                {t(
                  'Official prices are in US dollars. At ¥{{rate}} = $1, the real multiplier is the multiplier ÷ {{rate}}.',
                  { rate: usdCnyRate }
                )}
              </dd>
            </div>
            <div>
              <dt className='text-foreground font-medium'>
                {t('Models from China')}
              </dt>
              <dd className='mt-0.5'>
                {t(
                  'Official prices are in yuan, written as $ at par. ¥1 buys $1 of credit, so the real multiplier is the multiplier itself.'
                )}
              </dd>
            </div>
          </dl>
        )}
      </div>
      <p className='text-muted-foreground mt-3 text-xs'>{notes.join(' · ')}</p>
    </LandingSection>
  )
}
