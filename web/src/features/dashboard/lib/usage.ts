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
import type { QuotaDataItem } from '../types'
import { calculateDashboardStats } from './stats'

export type DashboardRangeId = '24h' | '7d' | '30d'

export type DashboardRange = {
  id: DashboardRangeId
  /** i18n key */
  labelKey: string
  seconds: number
  /** Width of one trend bucket */
  stepSeconds: number
}

const HOUR = 3600
const DAY = 24 * HOUR

export const DASHBOARD_RANGES: readonly DashboardRange[] = [
  { id: '24h', labelKey: 'Last 24 hours', seconds: DAY, stepSeconds: HOUR },
  { id: '7d', labelKey: 'Last 7 days', seconds: 7 * DAY, stepSeconds: DAY },
  { id: '30d', labelKey: 'Last 30 days', seconds: 30 * DAY, stepSeconds: DAY },
]

export type DashboardGranularityId = 'hour' | 'day'

/** How the trend groups usage; each range starts on its own step. */
export const DASHBOARD_GRANULARITIES: readonly {
  id: DashboardGranularityId
  labelKey: string
  stepSeconds: number
}[] = [
  { id: 'hour', labelKey: 'By hour', stepSeconds: HOUR },
  { id: 'day', labelKey: 'By day', stepSeconds: DAY },
]

export type UsageTotals = {
  quota: number
  standardQuota: number
  standardKnown: boolean
  splitKnown: boolean
  input: number
  output: number
  tokens: number
  requests: number
  cacheRead: number
  cacheWrite: number
}

/** Totals of the usage rows whose bucket starts at or after `fromTimestamp`. */
export function summarizeUsage(
  items: readonly QuotaDataItem[],
  fromTimestamp = 0
): UsageTotals {
  const rows = items.filter((item) => item.created_at >= fromTimestamp)
  const stats = calculateDashboardStats(rows)
  let standardQuota = 0
  let standardCount = 0
  let splitCount = 0
  let input = 0
  let output = 0
  for (const row of rows) {
    standardQuota += Math.max(0, Number(row.standard_quota) || 0)
    standardCount += Math.max(0, Number(row.standard_count) || 0)
    splitCount += Math.max(0, Number(row.token_split_count) || 0)
    input += Math.max(0, Number(row.prompt_tokens) || 0)
    output += Math.max(0, Number(row.completion_tokens) || 0)
  }
  return {
    quota: stats.totalQuota,
    standardQuota,
    standardKnown: standardCount === stats.totalCount,
    splitKnown: splitCount === stats.totalCount,
    input,
    output,
    tokens: stats.totalTokens,
    requests: stats.totalCount,
    cacheRead: stats.totalCacheReadTokens,
    cacheWrite: stats.totalCacheCreationTokens,
  }
}

export type UsageTrendPoint = {
  /** Bucket start, unix seconds */
  start: number
  tokens: number
  cacheRead: number
  cacheWrite: number
}

/**
 * Usage per time bucket across the whole window, oldest first. Buckets end on
 * a local hour (or local midnight for daily steps) and empty ones are kept,
 * so the trend never skips a period without traffic.
 */
export function buildUsageTrend(
  items: readonly QuotaDataItem[],
  windowStart: number,
  windowEnd: number,
  stepSeconds: number
): UsageTrendPoint[] {
  const boundary = new Date(windowEnd * 1000)
  if (stepSeconds >= DAY) boundary.setHours(24, 0, 0, 0)
  else boundary.setMinutes(60, 0, 0)
  const alignedEnd = Math.floor(boundary.getTime() / 1000)
  const count = Math.max(1, Math.ceil((alignedEnd - windowStart) / stepSeconds))
  const firstStart = alignedEnd - count * stepSeconds

  const points: UsageTrendPoint[] = Array.from({ length: count }, (_, i) => ({
    start: firstStart + i * stepSeconds,
    tokens: 0,
    cacheRead: 0,
    cacheWrite: 0,
  }))
  for (const item of items) {
    const index = Math.floor((item.created_at - firstStart) / stepSeconds)
    const point = points[index]
    if (!point) continue
    point.tokens += Number(item.token_used) || 0
    point.cacheRead += Math.max(0, Number(item.cache_read_tokens) || 0)
    point.cacheWrite += Math.max(0, Number(item.cache_creation_tokens) || 0)
  }
  return points
}

export type UsageShare = {
  /** Empty for the row that gathers everything outside the named groups */
  label: string
  tokens: number
  quota: number
  requests: number
  /** Share of all tokens in the window, 0–1 */
  share: number
}

/**
 * Usage grouped by a label of each row — its model by default, or its
 * provider — largest first. Rows without a label and groups beyond `limit`
 * are gathered into one trailing row with an empty label, so the shares
 * always add up to the whole window.
 */
export function rankUsage(
  items: readonly QuotaDataItem[],
  limit: number,
  labelOf: (item: QuotaDataItem) => string = (item) => item.model_name || ''
): UsageShare[] {
  const groups = new Map<string, UsageShare>()
  for (const item of items) {
    const label = labelOf(item)
    const entry = groups.get(label) ?? {
      label,
      tokens: 0,
      quota: 0,
      requests: 0,
      share: 0,
    }
    entry.tokens += Number(item.token_used) || 0
    entry.quota += Number(item.quota) || 0
    entry.requests += Number(item.count) || 0
    groups.set(label, entry)
  }

  const unlabelled = groups.get('')
  groups.delete('')
  const ranked = [...groups.values()].sort(
    (a, b) => b.tokens - a.tokens || b.requests - a.requests
  )
  const rows = ranked.slice(0, limit)
  const rest = [...ranked.slice(limit), ...(unlabelled ? [unlabelled] : [])]
  if (rest.length > 0) {
    rows.push(
      rest.reduce<UsageShare>(
        (other, entry) => ({
          label: '',
          tokens: other.tokens + entry.tokens,
          quota: other.quota + entry.quota,
          requests: other.requests + entry.requests,
          share: 0,
        }),
        { label: '', tokens: 0, quota: 0, requests: 0, share: 0 }
      )
    )
  }
  const totalTokens = rows.reduce((sum, row) => sum + row.tokens, 0)
  return rows.map((row) => ({
    ...row,
    share: totalTokens > 0 ? row.tokens / totalTokens : 0,
  }))
}

export type TrendCoordinate = { x: number; y: number }

/**
 * Position each value on a 100×100 canvas (y grows downwards) against the
 * given maximum. A single value sits in the middle of the width.
 */
export function toTrendCoordinates(
  values: readonly number[],
  max: number
): TrendCoordinate[] {
  const span = Math.max(values.length - 1, 1)
  return values.map((value, index) => ({
    x: values.length === 1 ? 50 : (index / span) * 100,
    y: max > 0 ? 100 - (Math.min(value, max) / max) * 100 : 100,
  }))
}

/**
 * Smooth SVG path through the coordinates. Control points share the midpoint
 * x of each segment, so the curve never overshoots a value.
 */
export function buildTrendPath(
  coordinates: readonly TrendCoordinate[]
): string {
  if (coordinates.length === 0) return ''
  const [first, ...rest] = coordinates
  let path = `M${first.x} ${first.y}`
  let previous = first
  for (const point of rest) {
    const midX = (previous.x + point.x) / 2
    path += `C${midX} ${previous.y} ${midX} ${point.y} ${point.x} ${point.y}`
    previous = point
  }
  return path
}

/** A round axis maximum at or above the largest value (1, 2 or 5 × 10ⁿ). */
export function niceTrendMax(largest: number): number {
  if (!(largest > 0)) return 1
  const magnitude = 10 ** Math.floor(Math.log10(largest))
  const scaled = largest / magnitude
  let step = 10
  if (scaled <= 1) step = 1
  else if (scaled <= 2) step = 2
  else if (scaled <= 5) step = 5
  return step * magnitude
}
