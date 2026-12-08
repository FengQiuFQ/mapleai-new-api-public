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
import { useTranslation } from 'react-i18next'

import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { formatCompactNumber, formatPercent } from '@/lib/format'
import { getLobeIcon } from '@/lib/lobe-icon'

import type { UsageShare } from '../../lib/usage'

type ProviderBreakdownCardProps = {
  providers: UsageShare[]
  /** Icon name of each provider, keyed by the provider's name */
  icons: ReadonlyMap<string, string | undefined>
  /** Already translated, e.g. "Last 24 hours" */
  rangeLabel: string
}

/** How the tokens of the selected range split across model providers. */
export function ProviderBreakdownCard(props: ProviderBreakdownCardProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)

  return (
    <section className='bg-card overflow-hidden rounded-xl border'>
      <header className='flex items-center justify-between gap-3 border-b px-4 py-3.5 sm:px-5'>
        <h3 className='text-muted-foreground text-xs font-medium tracking-wide uppercase'>
          {t('By provider')}
        </h3>
        <span className='text-muted-foreground text-xs'>
          {props.rangeLabel}
        </span>
      </header>

      <ul className='divide-y'>
        {props.providers.map((row) => (
          <li
            key={row.label || 'other'}
            className='grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-4 gap-y-2 px-4 py-3 sm:px-5'
          >
            <span className='flex min-w-0 items-center gap-2.5'>
              <span
                aria-hidden='true'
                className='bg-muted/40 text-foreground flex size-7 shrink-0 items-center justify-center rounded-md border'
              >
                {getLobeIcon(props.icons.get(row.label), 14)}
              </span>
              <span className='truncate text-sm font-medium'>
                {row.label || t('Other')}
              </span>
            </span>
            <span className='text-muted-foreground text-end text-xs tabular-nums'>
              <span className='text-foreground font-medium'>
                {formatQuotaWithCurrency(row.quota)}
              </span>
              {' · '}
              {formatCompactNumber(row.tokens, locale)}
              {' · '}
              {formatPercent(row.share * 100)}
            </span>
            <span
              aria-hidden='true'
              className='bg-primary/10 col-span-2 h-1.5 overflow-hidden rounded-full'
            >
              <span
                className='bg-primary block h-full rounded-full'
                style={{ width: `${Math.max(row.share * 100, 1)}%` }}
              />
            </span>
          </li>
        ))}
      </ul>
    </section>
  )
}
