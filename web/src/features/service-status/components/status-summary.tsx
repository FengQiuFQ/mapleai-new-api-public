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

import { formatLatency } from '@/features/performance-metrics/lib/format'
import { formatPercent } from '@/lib/format'

import { getAvailability } from '../lib/status'
import type { ServiceStatusData } from '../types'

export function StatusSummary(props: { data: ServiceStatusData }) {
  const { t } = useTranslation()
  const availability = getAvailability(
    props.data.availability ?? props.data.overall
  )
  return (
    <dl className='text-muted-foreground flex flex-wrap items-center gap-x-4 gap-y-1 text-xs tabular-nums'>
      <div className='flex items-center gap-1.5'>
        <dt>{t('24-hour availability')}</dt>
        <dd className='text-foreground font-medium'>
          {availability == null ? '—' : formatPercent(availability)}
        </dd>
      </div>
      <div className='flex items-center gap-1.5'>
        <dt>{t('First token')}</dt>
        <dd className='text-foreground font-medium'>
          {formatLatency(props.data.overall.avg_ttft_ms ?? Number.NaN)}
        </dd>
      </div>
    </dl>
  )
}
