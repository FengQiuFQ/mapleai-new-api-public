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

import type { QuotaDataItem } from '../../types'
import {
  buildTrendPath,
  buildUsageTrend,
  DASHBOARD_GRANULARITIES,
  niceTrendMax,
  rankUsage,
  summarizeUsage,
  toTrendCoordinates,
} from '../usage'

const HOUR = 3600

/** A local hour boundary, so buckets line up in every time zone. */
const NOON = Math.floor(new Date(2026, 0, 15, 12, 0, 0).getTime() / 1000)

function row(
  model: string,
  createdAt: number,
  tokens: number,
  extra: Partial<QuotaDataItem> = {}
): QuotaDataItem {
  return {
    model_name: model,
    created_at: createdAt,
    token_used: tokens,
    count: 1,
    quota: tokens * 2,
    ...extra,
  } as QuotaDataItem
}

describe('summarizeUsage', () => {
  it('distinguishes missing token splits from measured zero and incomplete history', () => {
    const measured = row('measured', NOON, 0, {
      prompt_tokens: 0,
      completion_tokens: 0,
      token_split_count: 1,
    })
    expect(summarizeUsage([measured])).toMatchObject({
      splitKnown: true,
      input: 0,
      output: 0,
    })
    expect(summarizeUsage([measured, row('legacy', NOON, 8)])).toMatchObject({
      splitKnown: false,
      tokens: 8,
    })
  })
  it('keeps actual and standard spending distinct and totals measured input and output', () => {
    expect(
      summarizeUsage([
        row('alpha', NOON, 14, {
          quota: 30,
          standard_quota: 200,
          standard_count: 1,
          token_split_count: 1,
          prompt_tokens: 11,
          completion_tokens: 3,
        }),
        row('alpha', NOON, 10, {
          quota: 20,
          standard_quota: 100,
          standard_count: 1,
          token_split_count: 1,
          prompt_tokens: 6,
          completion_tokens: 4,
        }),
      ])
    ).toEqual({
      quota: 50,
      standardQuota: 300,
      standardKnown: true,
      splitKnown: true,
      tokens: 24,
      input: 17,
      output: 7,
      requests: 2,
      cacheRead: 0,
      cacheWrite: 0,
    })
  })

  it('does not invent a standard total for history with missing pricing snapshots', () => {
    expect(summarizeUsage([row('legacy', NOON, 14)])).toMatchObject({
      quota: 28,
      standardKnown: false,
      splitKnown: false,
    })
  })
  it('adds up only the rows at or after the given start', () => {
    const items = [
      row('alpha', NOON - 2 * HOUR, 100),
      row('alpha', NOON, 40, { cache_read_tokens: 7 }),
      row('beta', NOON + HOUR, 60, { cache_creation_tokens: 3 }),
    ]

    expect(summarizeUsage(items, NOON)).toEqual({
      quota: 200,
      standardQuota: 0,
      standardKnown: false,
      splitKnown: false,
      input: 0,
      output: 0,
      tokens: 100,
      requests: 2,
      cacheRead: 7,
      cacheWrite: 3,
    })
  })

  it('returns zeros when there are no rows', () => {
    expect(summarizeUsage([])).toEqual({
      quota: 0,
      standardQuota: 0,
      standardKnown: true,
      splitKnown: true,
      input: 0,
      output: 0,
      tokens: 0,
      requests: 0,
      cacheRead: 0,
      cacheWrite: 0,
    })
  })
})

describe('buildUsageTrend', () => {
  it('keeps the hours without traffic so the trend has no gaps', () => {
    const items = [
      row('alpha', NOON - 3 * HOUR, 10),
      row('beta', NOON - 3 * HOUR, 5),
      row('alpha', NOON - HOUR, 20),
    ]

    const trend = buildUsageTrend(items, NOON - 3 * HOUR, NOON - 1, HOUR)

    expect(trend.map((point) => point.start)).toEqual([
      NOON - 3 * HOUR,
      NOON - 2 * HOUR,
      NOON - HOUR,
    ])
    expect(trend.map((point) => point.tokens)).toEqual([15, 0, 20])
  })

  it('ignores rows outside the window and negative cache counts', () => {
    const items = [
      row('alpha', NOON - 10 * HOUR, 999),
      row('alpha', NOON - HOUR, 20, { cache_read_tokens: -4 }),
    ]

    const trend = buildUsageTrend(items, NOON - 2 * HOUR, NOON - 1, HOUR)

    expect(trend.map((point) => point.tokens)).toEqual([0, 20])
    expect(trend.map((point) => point.cacheRead)).toEqual([0, 0])
  })

  it('grouped by day, a 24-hour window splits at local midnight into two days', () => {
    const daily = DASHBOARD_GRANULARITIES.find((item) => item.id === 'day')
    const yesterday = Math.floor(new Date(2026, 0, 14).getTime() / 1000)
    const today = Math.floor(new Date(2026, 0, 15).getTime() / 1000)
    const items = [
      row('alpha', NOON - 13 * HOUR, 10),
      row('alpha', NOON - HOUR, 20),
      row('beta', NOON - HOUR, 5),
    ]

    const trend = buildUsageTrend(
      items,
      NOON - 24 * HOUR,
      NOON,
      daily?.stepSeconds ?? 0
    )

    expect(trend.map((point) => point.start)).toEqual([yesterday, today])
    expect(trend.map((point) => point.tokens)).toEqual([10, 25])
  })
})

describe('rankUsage', () => {
  it('orders models by tokens and gathers the rest into one unnamed row', () => {
    const items = [
      row('small', NOON, 10),
      row('large', NOON, 60),
      row('medium', NOON, 20),
      row('tiny', NOON, 10),
    ]

    const ranked = rankUsage(items, 2)

    expect(ranked.map((entry) => entry.label)).toEqual(['large', 'medium', ''])
    expect(ranked.map((entry) => entry.tokens)).toEqual([60, 20, 20])
    expect(ranked.map((entry) => entry.share)).toEqual([0.6, 0.2, 0.2])
    expect(ranked[2].requests).toBe(2)
  })

  it('reports a zero share instead of dividing by zero', () => {
    expect(rankUsage([row('idle', NOON, 0)], 5)).toEqual([
      { label: 'idle', tokens: 0, quota: 0, requests: 1, share: 0 },
    ])
  })

  it('groups rows by the given label and keeps unlabelled usage in the unnamed row', () => {
    const providers: Record<string, string> = {
      'alpha-large': 'Alpha',
      'alpha-small': 'Alpha',
      'beta-one': 'Beta',
    }
    const items = [
      row('alpha-large', NOON, 50),
      row('alpha-small', NOON, 10),
      row('beta-one', NOON, 30),
      row('unlisted', NOON, 10),
    ]

    const ranked = rankUsage(
      items,
      5,
      (item) => providers[item.model_name ?? ''] ?? ''
    )

    expect(ranked.map((entry) => entry.label)).toEqual(['Alpha', 'Beta', ''])
    expect(ranked.map((entry) => entry.tokens)).toEqual([60, 30, 10])
    expect(ranked.map((entry) => entry.share)).toEqual([0.6, 0.3, 0.1])
  })

  it('returns nothing when there are no rows', () => {
    expect(rankUsage([], 5)).toEqual([])
  })
})

describe('trend geometry', () => {
  it('spreads values across the width and measures height from the top', () => {
    expect(toTrendCoordinates([0, 50, 100], 100)).toEqual([
      { x: 0, y: 100 },
      { x: 50, y: 50 },
      { x: 100, y: 0 },
    ])
  })

  it('centres a single value and clamps values above the maximum', () => {
    expect(toTrendCoordinates([250], 100)).toEqual([{ x: 50, y: 0 }])
  })

  it('draws a flat baseline when the maximum is zero', () => {
    expect(toTrendCoordinates([0, 0], 0)).toEqual([
      { x: 0, y: 100 },
      { x: 100, y: 100 },
    ])
  })

  it('joins the points with curves that keep each value as an end point', () => {
    expect(
      buildTrendPath([
        { x: 0, y: 100 },
        { x: 100, y: 0 },
      ])
    ).toBe('M0 100C50 100 50 0 100 0')
    expect(buildTrendPath([])).toBe('')
  })

  it.each([
    [0, 1],
    [-5, 1],
    [1, 1],
    [1.2, 2],
    [37, 50],
    [50, 50],
    [640, 1000],
    [136_010_000, 200_000_000],
  ])('rounds an axis maximum of %d up to %d', (largest, expected) => {
    expect(niceTrendMax(largest)).toBe(expected)
  })
})
