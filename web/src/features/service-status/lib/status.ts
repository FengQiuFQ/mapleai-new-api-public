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
import type { TFunction } from 'i18next'

import type { StatusVariant } from '@/components/status-badge'
import { getSuccessRateLevel } from '@/features/performance-metrics/lib/format'
import dayjs from '@/lib/dayjs'

import {
  SERVICE_STATUS_RANGES,
  type ServiceStatusGroup,
  type ServiceStatusRange,
  type ServiceStatusStats,
} from '../types'

export type ServiceHealth = 'healthy' | 'degraded' | 'down' | 'no_data'

export function isServiceStatusRange(
  value: unknown
): value is ServiceStatusRange {
  return SERVICE_STATUS_RANGES.some((range) => range === value)
}

/** Availability in percent, or null when the period had no requests. */
export function getAvailability(stats: ServiceStatusStats): number | null {
  if (stats.aggregated === false || stats.request_count <= 0) return null
  return (stats.success_count / stats.request_count) * 100
}

/** The newest wall-clock slot remains authoritative even when sampling stops.
 * Missing samples never inherit an older healthy period. */
export function getLatestMeasuredStats(
  group: ServiceStatusGroup
): ServiceStatusStats {
  return (
    group.buckets.reduce<ServiceStatusGroup['buckets'][number] | undefined>(
      (latest, bucket) =>
        !latest || bucket.start > latest.start ? bucket : latest,
      undefined
    ) ?? group
  )
}

export function isLowCacheRate(stats: ServiceStatusStats): boolean {
  return (
    stats.aggregated !== false &&
    (stats.request_count > 0 || (stats.cache_total_tokens ?? 0) > 0) &&
    stats.cache_rate != null &&
    Number.isFinite(stats.cache_rate) &&
    stats.cache_rate >= 0 &&
    stats.cache_rate < 0.3
  )
}

export function getStatusSegmentClass(stats: ServiceStatusStats): string {
  if (stats.aggregated === false) return 'bg-transparent'
  if (stats.request_count < (stats.minimum_sample ?? 1)) {
    return SERVICE_HEALTH_SEGMENT_CLASS.no_data
  }
  return isLowCacheRate(stats)
    ? 'bg-black dark:ring-1 dark:ring-white/30'
    : SERVICE_HEALTH_SEGMENT_CLASS[getServiceHealth(stats)]
}

/**
 * Grades a period on the success-rate scale the model plaza already uses
 * (`getSuccessRateLevel`), so both pages read the same data the same way.
 */
export function getServiceHealth(stats: ServiceStatusStats): ServiceHealth {
  const availability = getAvailability(stats)
  if (availability == null || stats.request_count < (stats.minimum_sample ?? 1)) {
    return 'no_data'
  }
  const level = getSuccessRateLevel(availability)
  if (level === 'excellent' || level === 'good') return 'healthy'
  if (level === 'warning') return 'degraded'
  return 'down'
}

export function getServiceHealthLabel(
  health: ServiceHealth,
  t: TFunction
): string {
  switch (health) {
    case 'healthy':
      return t('Healthy')
    case 'degraded':
      return t('Degraded')
    case 'down':
      return t('Down')
    default:
      return t('No data')
  }
}

/** Theme tokens only; every use is paired with a text label. */
export const SERVICE_HEALTH_SEGMENT_CLASS: Record<ServiceHealth, string> = {
  healthy: 'bg-success',
  degraded: 'bg-warning',
  down: 'bg-destructive',
  no_data: 'bg-muted-foreground/15',
}

export const SERVICE_HEALTH_BADGE_VARIANT: Record<
  ServiceHealth,
  StatusVariant
> = {
  healthy: 'success',
  degraded: 'warning',
  down: 'danger',
  no_data: 'neutral',
}

/** Groups with traffic first; the server's name order is kept within each part. */
export function orderGroupsForDisplay(
  groups: ServiceStatusGroup[]
): ServiceStatusGroup[] {
  return [
    ...groups.filter((group) => group.request_count > 0),
    ...groups.filter((group) => group.request_count <= 0),
  ]
}

export function countGroupsByHealth(
  groups: ServiceStatusGroup[]
): Record<ServiceHealth, number> {
  const counts: Record<ServiceHealth, number> = {
    healthy: 0,
    degraded: 0,
    down: 0,
    no_data: 0,
  }
  for (const group of groups) {
    counts[getServiceHealth(getLatestMeasuredStats(group))] += 1
  }
  return counts
}

/**
 * A bucket's span in local time, e.g. "09-14 11:10 – 11:15". The end repeats
 * the date only when it falls on another day.
 */
export function formatBucketRange(start: number, end: number): string {
  const from = dayjs.unix(start)
  const to = dayjs.unix(end)
  const endFormat = from.isSame(to, 'day') ? 'HH:mm' : 'MM-DD HH:mm'
  return `${from.format('MM-DD HH:mm')} – ${to.format(endFormat)}`
}
