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
import { Activity, Gauge, Wallet, Zap } from 'lucide-react'
import { useId, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { toIntlLocale } from '@/i18n/languages'
import { formatCurrencyFromUSD } from '@/lib/currency'
import { formatCompactNumber, formatNumber } from '@/lib/format'
import { useSystemConfigStore } from '@/stores/system-config-store'

/** Illustrative figures only; the preview is labelled as sample data. */
const SAMPLE = {
  balance: 128.4,
  spentToday: 3.27,
  requestsToday: 1284,
  averageSeconds: 1.9,
  tokens: 1_280_000,
  recent: [
    { tokens: 12_480, cost: 0.0312 },
    { tokens: 3920, cost: 0.0094 },
    { tokens: 860, cost: 0.0011 },
  ],
} as const

// A smooth day of traffic: a morning climb, a lunch dip, an afternoon peak.
const TREND_LINE =
  'M0 78 C24 76 36 70 52 62 S84 34 104 32 S132 46 150 48 S184 22 206 18 S244 30 262 40 S300 52 320 46'
const TREND_AREA = `${TREND_LINE} L320 96 L0 96 Z`

type ConsolePreviewProps = {
  /** Model ids shown in the recent-usage rows, most requested first. */
  modelNames: readonly string[]
}

/**
 * A still of the console dashboard with sample figures, so visitors can see
 * what they get before signing up. Static markup and one inline SVG: no chart
 * library, no data fetching.
 */
export function ConsolePreview(props: ConsolePreviewProps) {
  const { t, i18n } = useTranslation()
  const gradientId = useId()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  // The currency formatter reads the display currency from the store.
  useSystemConfigStore((state) => state.config.currency)
  const money = (value: number) =>
    formatCurrencyFromUSD(value, { locale, digitsSmall: 4 })
  const recent = props.modelNames.slice(0, SAMPLE.recent.length)

  const stats: { icon: ReactNode; label: string; value: string }[] = [
    { icon: <Wallet />, label: t('Balance'), value: money(SAMPLE.balance) },
    {
      icon: <Zap />,
      label: t('Spent today'),
      value: money(SAMPLE.spentToday),
    },
    {
      icon: <Activity />,
      label: t('Requests today'),
      value: formatNumber(SAMPLE.requestsToday, locale),
    },
    {
      icon: <Gauge />,
      label: t('Average response'),
      value: `${formatNumber(SAMPLE.averageSeconds, locale)}s`,
    },
  ]

  return (
    <figure className='bg-card overflow-hidden rounded-xl border'>
      <figcaption className='flex h-11 items-center justify-between border-b px-4'>
        <span className='text-sm font-semibold'>{t('Dashboard')}</span>
        <span className='text-muted-foreground rounded-full border px-2 py-0.5 text-[11px] font-medium'>
          {t('Sample data')}
        </span>
      </figcaption>

      <div aria-hidden='true'>
        <dl className='bg-border grid grid-cols-2 gap-px border-b sm:grid-cols-4'>
          {stats.map((stat) => (
            <div key={stat.label} className='bg-card min-w-0 px-4 py-3.5'>
              <span className='text-muted-foreground bg-muted/60 flex size-7 items-center justify-center rounded-md border [&_svg]:size-3.5'>
                {stat.icon}
              </span>
              <dt className='text-muted-foreground mt-3 truncate text-[11px] font-medium tracking-wide uppercase'>
                {stat.label}
              </dt>
              <dd className='mt-1 truncate text-lg leading-7 font-semibold tracking-tight tabular-nums'>
                {stat.value}
              </dd>
            </div>
          ))}
        </dl>

        <div className='border-b px-4 pt-3.5 pb-2'>
          <p className='text-muted-foreground text-[11px] font-medium tracking-wide uppercase'>
            {t('Token usage trend')}
          </p>
          <p className='mt-1 text-lg leading-7 font-semibold tracking-tight tabular-nums'>
            {formatCompactNumber(SAMPLE.tokens, locale)}
          </p>
          <svg
            viewBox='0 0 320 96'
            preserveAspectRatio='none'
            className='mt-2 h-24 w-full'
          >
            <defs>
              <linearGradient id={gradientId} x1='0' y1='0' x2='0' y2='1'>
                <stop
                  offset='0%'
                  stopColor='var(--primary)'
                  stopOpacity='0.22'
                />
                <stop
                  offset='100%'
                  stopColor='var(--primary)'
                  stopOpacity='0'
                />
              </linearGradient>
            </defs>
            {[24, 48, 72].map((y) => (
              <line
                key={y}
                x1='0'
                x2='320'
                y1={y}
                y2={y}
                stroke='var(--border)'
                strokeDasharray='3 4'
                vectorEffect='non-scaling-stroke'
              />
            ))}
            <path d={TREND_AREA} fill={`url(#${gradientId})`} />
            <path
              d={TREND_LINE}
              fill='none'
              stroke='var(--primary)'
              strokeWidth='1.75'
              vectorEffect='non-scaling-stroke'
            />
          </svg>
        </div>

        {recent.length > 0 && (
          <div className='px-4 py-3'>
            <p className='text-muted-foreground text-[11px] font-medium tracking-wide uppercase'>
              {t('Recent usage')}
            </p>
            <ul className='mt-2 divide-y'>
              {recent.map((name, index) => (
                <li
                  key={name}
                  className='flex items-center gap-4 py-2 text-[13px]'
                >
                  <span className='min-w-0 flex-1 truncate font-mono'>
                    {name}
                  </span>
                  <span className='text-muted-foreground tabular-nums'>
                    {formatCompactNumber(SAMPLE.recent[index].tokens, locale)}{' '}
                    {t('Tokens')}
                  </span>
                  <span className='w-20 text-right tabular-nums'>
                    {money(SAMPLE.recent[index].cost)}
                  </span>
                </li>
              ))}
            </ul>
          </div>
        )}
      </div>
    </figure>
  )
}
