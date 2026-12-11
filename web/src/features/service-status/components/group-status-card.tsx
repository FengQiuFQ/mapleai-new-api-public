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
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { GroupFreeFastBadge } from '@/components/fast-badge'
import { GroupMultiplierBadge } from '@/components/group-badge'
import { ProviderBadge } from '@/components/provider-badge'
import { StatusBadge } from '@/components/status-badge'
import { Card } from '@/components/ui/card'
import { GroupWatchButton } from '@/features/group-notifications/group-watch-button'
import { formatLatency } from '@/features/performance-metrics/lib/format'
import dayjs from '@/lib/dayjs'
import { formatPercent } from '@/lib/format'
import type { FreeFastSchedule } from '@/lib/free-fast'
import { GROUP_PLATFORM_INFO, type GroupPlatform } from '@/lib/group-provider'
import { getLobeIcon } from '@/lib/lobe-icon'
import { cn } from '@/lib/utils'

import {
  getAvailability,
  getServiceHealth,
  getServiceHealthLabel,
  getLatestMeasuredStats,
  SERVICE_HEALTH_BADGE_VARIANT,
} from '../lib/status'
import type { ServiceStatusGroup } from '../types'
import { QualityHistory } from './quality-history'
import { StatusStrip } from './status-strip'

interface GroupStatusCardProps extends FreeFastSchedule {
  group: ServiceStatusGroup
  stepSeconds: number
  windowEnd: number
  description?: string
  /** Price multiplier of the group as `/api/user/self/groups` returns it. */
  ratio?: number | string
  platform: GroupPlatform
  label?: string
  countdownSeconds?: number
  activeProbes?: boolean
}

export function GroupStatusCard(props: GroupStatusCardProps) {
  const { t } = useTranslation()
  const info = GROUP_PLATFORM_INFO[props.platform]
  const latest = getLatestMeasuredStats(props.group)
  const health = getServiceHealth(latest)
  const availability = getAvailability(props.group.availability ?? latest)
  const buckets = useMemo(
    () =>
      props.group.buckets
        .filter((bucket) => getAvailability(bucket) != null)
        .slice(-30),
    [props.group.buckets]
  )
  const ratio = Number(props.ratio)
  const showRatio = props.ratio != null && Number.isFinite(ratio)
  const label = props.label || props.group.group
  const showDescription = !!props.description && props.description !== label

  return (
    <Card
      size='sm'
      className='row-span-5 grid h-full min-w-0 grid-cols-1 grid-rows-subgrid gap-0 overflow-hidden rounded-lg px-5 py-5 shadow-none'
    >
      <div className='row-start-1 flex items-start justify-between gap-3 border-b pb-4'>
        <div
          aria-hidden='true'
          className='bg-muted flex size-11 shrink-0 items-center justify-center rounded-lg border'
        >
          {getLobeIcon(info.icon, 26)}
        </div>
        <div className='min-w-0 flex-1'>
          <div className='flex min-w-0 items-center gap-2'>
            <h4 className='truncate text-base font-semibold' title={label}>
              {label}
            </h4>
            <GroupWatchButton group={props.group.group} label={label} />
          </div>
          <div className='mt-1.5 flex flex-wrap items-center gap-2'>
            <ProviderBadge
              label={t(info.label)}
              colorText={false}
              copyable={false}
            />
            {showRatio && <GroupMultiplierBadge ratio={ratio} />}
            <GroupFreeFastBadge {...props} />
          </div>
          {showDescription && (
            <p
              className='text-muted-foreground mt-0.5 line-clamp-1 text-xs'
              title={props.description}
            >
              {props.description}
            </p>
          )}
        </div>
        <div className='flex shrink-0 items-center gap-1'>
          <StatusBadge
            label={
              health === 'no_data' && latest.request_count > 0
                ? t('Low sample count')
                : getServiceHealthLabel(health, t)
            }
            variant={SERVICE_HEALTH_BADGE_VARIANT[health]}
            copyable={false}
            type='text'
            className={cn(
              'shrink-0 pt-0.5',
              health === 'healthy' && 'text-(--service-healthy)',
              health === 'degraded' && 'text-(--service-unstable)'
            )}
          />
        </div>
      </div>

      <dl className='row-start-2 grid grid-cols-2 gap-3 py-6'>
        <GroupMetric
          label={t('24-hour availability')}
          value={availability == null ? '—' : formatPercent(availability)}
          criticalAvailability={availability != null && availability < 30}
        />
        <GroupMetric
          label={t('First token')}
          value={formatLatency(latest.p50_ttft_ms ?? Number.NaN)}
        />
      </dl>

      {props.activeProbes && (
        <p className='text-muted-foreground row-start-3 mb-3 text-[11px] tabular-nums'>
          {t('Latest check')} ·{' '}
          {props.group.last_probe_at
            ? dayjs.unix(props.group.last_probe_at).format('HH:mm:ss')
            : '—'}
        </p>
      )}

      {buckets.length > 0 && (
        <div className='row-start-4 self-start border-t pt-4'>
          <div className='text-muted-foreground mb-2 flex items-center justify-between gap-2 text-xs'>
            <span>
              {t('Recent {{count}} records', { count: buckets.length })}
            </span>
            {props.activeProbes && (
              <span className='tabular-nums'>
                {t('Refresh in {{seconds}}s', {
                  seconds: props.countdownSeconds ?? 60,
                })}
              </span>
            )}
          </div>
          <StatusStrip
            group={props.group.group}
            buckets={buckets}
            stepSeconds={props.stepSeconds}
            windowEnd={props.windowEnd}
          />
          <div
            aria-hidden='true'
            className='text-muted-foreground mt-1.5 flex justify-between text-[11px]'
          >
            <span>{t('Past')}</span>
            <span>{t('Now')}</span>
          </div>
        </div>
      )}
      <QualityHistory
        enabled={props.group.quality_enabled}
        events={props.group.quality_history}
      />
    </Card>
  )
}

function GroupMetric(props: {
  label: string
  value: string
  criticalAvailability?: boolean
}) {
  return (
    <div className='min-w-0'>
      <dt className='text-muted-foreground truncate text-xs'>{props.label}</dt>
      <dd
        className={`mt-2 truncate text-xl font-semibold tracking-tight tabular-nums ${props.criticalAvailability ? 'inline-flex rounded-md bg-gray-950 px-1.5 text-white ring-1 ring-gray-950/15 dark:bg-black dark:text-rose-400 dark:ring-rose-500/50' : ''}`}
      >
        {props.value}
      </dd>
    </div>
  )
}
