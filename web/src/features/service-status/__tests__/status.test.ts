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
import { describe, expect, it } from 'vitest'

import {
  countGroupsByHealth,
  formatBucketRange,
  getAvailability,
  getServiceHealth,
  getLatestMeasuredStats,
  getStatusSegmentClass,
  isServiceStatusRange,
  orderGroupsForDisplay,
} from '../lib/status'
import type { ServiceStatusGroup, ServiceStatusStats } from '../types'

function stats(requests: number, successes: number): ServiceStatusStats {
  return {
    request_count: requests,
    success_count: successes,
    avg_latency_ms: null,
    avg_ttft_ms: null,
  }
}

function group(
  name: string,
  requests: number,
  successes: number
): ServiceStatusGroup {
  return { group: name, ...stats(requests, successes), buckets: [] }
}

function localSeconds(day: number, hour: number, minute: number): number {
  return new Date(2026, 8, day, hour, minute).getTime() / 1000
}

describe('getAvailability', () => {
  it('keeps the latest unknown slot visible instead of inheriting old healthy traffic', () => {
    const row = group('test', 100, 99)
    row.buckets = [
      { start: 20, ...stats(5, 0) },
      { start: 30, ...stats(0, 0) },
      { start: 10, ...stats(95, 95) },
    ]
    expect(getAvailability(getLatestMeasuredStats(row))).toBeNull()
    expect(getLatestMeasuredStats(row)).toBe(row.buckets[1])
  })

  it('shows a black cache bar below 30% while missing cache stays in its availability band', () => {
    expect(
      getStatusSegmentClass({ ...stats(5, 5), cache_rate: 0.299 })
    ).toContain('bg-black')
    expect(
      getStatusSegmentClass({ ...stats(5, 5), cache_rate: 0.3 })
    ).not.toContain('bg-black')
    expect(
      getStatusSegmentClass({ ...stats(0, 0), cache_rate: null })
    ).toContain('bg-muted')
    expect(getStatusSegmentClass({ ...stats(0, 0), cache_rate: 0 })).toContain(
      'bg-muted'
    )
    expect(
      getStatusSegmentClass({
        ...stats(0, 0),
        cache_rate: 0,
        cache_total_tokens: 10,
      })
    ).toContain('bg-muted')
  })
  it('keeps explicitly missing buckets neutral even with contradictory stale counters', () => {
    const missing = { ...stats(10, 10), aggregated: false, cache_rate: 0 }
    expect(getAvailability(missing)).toBeNull()
    expect(getStatusSegmentClass(missing)).toBe('bg-transparent')
  })
  it('returns null for a period without requests instead of 0%', () => {
    expect(getAvailability(stats(0, 0))).toBeNull()
  })

  it('returns the share of successful requests in percent', () => {
    expect(getAvailability(stats(20, 19))).toBe(95)
  })
})

describe('getServiceHealth', () => {
  it('keeps a measured but insufficient production sample neutral', () => {
    const measured = {
      ...stats(49, 49),
      minimum_sample: 50,
      aggregated: true,
      cache_rate: 0.2,
    }
    expect(getAvailability(measured)).toBe(100)
    expect(getServiceHealth(measured)).toBe('no_data')
    expect(getStatusSegmentClass(measured)).toContain('bg-muted')
  })

  it.each([
    ['no requests', 0, 0, 'no_data'],
    ['every request succeeding', 20, 20, 'healthy'],
    ['exactly 90% succeeding', 10, 9, 'healthy'],
    ['just under 90% succeeding', 100, 89, 'degraded'],
    ['exactly 70% succeeding', 10, 7, 'degraded'],
    ['just under 70% succeeding', 10, 6, 'down'],
    ['every request failing', 5, 0, 'down'],
  ])('grades %s as %s', (_label, requests, successes, expected) => {
    expect(getServiceHealth(stats(requests, successes))).toBe(expected)
  })
})

describe('orderGroupsForDisplay', () => {
  it('puts groups with traffic first and keeps the server order within each part', () => {
    const ordered = orderGroupsForDisplay([
      group('a-idle', 0, 0),
      group('b', 3, 3),
      group('c-idle', 0, 0),
      group('d', 1, 0),
    ])
    expect(ordered.map((item) => item.group)).toEqual([
      'b',
      'd',
      'a-idle',
      'c-idle',
    ])
  })
})

describe('countGroupsByHealth', () => {
  it('counts every health level, including groups without data', () => {
    expect(
      countGroupsByHealth([
        group('a', 10, 10),
        group('b', 10, 10),
        group('c', 10, 8),
        group('d', 10, 1),
        group('e', 0, 0),
      ])
    ).toEqual({ healthy: 2, degraded: 1, down: 1, no_data: 1 })
  })
})

describe('formatBucketRange', () => {
  it('omits the end date when the period ends on the same day', () => {
    expect(
      formatBucketRange(localSeconds(14, 11, 10), localSeconds(14, 11, 15))
    ).toBe('09-14 11:10 – 11:15')
  })

  it('repeats the date when the period ends on another day', () => {
    expect(
      formatBucketRange(localSeconds(14, 23, 0), localSeconds(15, 0, 0))
    ).toBe('09-14 23:00 – 09-15 00:00')
  })
})

describe('isServiceStatusRange', () => {
  it.each(['90m', '24h', '7d', '30d'])('accepts %s', (value) => {
    expect(isServiceStatusRange(value)).toBe(true)
  })

  it.each(['1h', '', '24H', undefined, 24])('rejects %s', (value) => {
    expect(isServiceStatusRange(value)).toBe(false)
  })
})
