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
import { beforeEach, expect, it } from 'vitest'

import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import { subscriptionPlanSchema } from '../types'
import {
  formValuesToPlanPayload,
  getPlanFormSchema,
  planToFormValues,
} from './plan-form'

const t = ((key: string) => key) as TFunction
const plan = () =>
  subscriptionPlanSchema.parse({
    id: 4,
    title: 'Window fixture',
    price_amount: 10,
    duration_unit: 'month',
    duration_value: 1,
    quota_reset_period: 'never',
    enabled: true,
    sort_order: 0,
    max_purchase_per_user: 0,
    total_amount: 0,
    group_name: 'research',
    daily_limit: 1000000,
    weekly_limit: 4000000,
    monthly_limit: 12000000,
    daily_reset_mode: 'anchored_24h',
    window_timezone: 'Asia/Shanghai',
  })

beforeEach(() => {
  useSystemConfigStore.setState((state) => ({
    config: { ...state.config, currency: { ...DEFAULT_CURRENCY_CONFIG } },
  }))
})

it('edits and saves the group and concurrent window policy without leaking draft fields', () => {
  const values = planToFormValues(plan())
  values.daily_limit_dollars = '2.50'
  values.group_name = 'production'
  values.window_timezone = 'America/New_York'
  const parsed = getPlanFormSchema(t).parse(values)
  const payload = formValuesToPlanPayload(parsed).plan
  expect(payload).toMatchObject({
    group_name: 'production',
    daily_limit: 1250000,
    weekly_limit: 4000000,
    monthly_limit: 12000000,
    daily_reset_mode: 'anchored_24h',
    window_timezone: 'America/New_York',
  })
  expect(payload).not.toHaveProperty('daily_limit_dollars')
  expect(payload).not.toHaveProperty('weekly_limit_dollars')
  expect(payload).not.toHaveProperty('monthly_limit_dollars')
})

it('preserves unedited integer limits across display-currency rounding', () => {
  useSystemConfigStore.setState((state) => ({
    config: {
      ...state.config,
      currency: {
        ...DEFAULT_CURRENCY_CONFIG,
        quotaDisplayType: 'CNY',
        usdExchangeRate: 7.3,
      },
    },
  }))
  const original = { ...plan(), weekly_limit: Number.MAX_SAFE_INTEGER - 2 }
  const values = planToFormValues(original)
  values.title = 'Only the title changed'
  const payload = formValuesToPlanPayload(
    getPlanFormSchema(t).parse(values)
  ).plan
  expect(payload.weekly_limit).toBe(original.weekly_limit)
  expect(payload.daily_limit).toBe(original.daily_limit)
})

it.each(['0.0000000000001', '-1', 'NaN', '1e20', ''])(
  'associates an invalid or sub-unit window amount with its field: %s',
  (draft) => {
    const values = { ...planToFormValues(plan()), daily_limit_dollars: draft }
    const parsed = getPlanFormSchema(t).safeParse(values)
    expect(parsed.success).toBe(false)
    if (!parsed.success) {
      expect(
        parsed.error.issues.some(
          (issue) => issue.path[0] === 'daily_limit_dollars'
        )
      ).toBe(true)
    }
  }
)

it('allows an explicit zero limit and rejects an invalid timezone', () => {
  const values = { ...planToFormValues(plan()), daily_limit_dollars: '0' }
  expect(
    formValuesToPlanPayload(getPlanFormSchema(t).parse(values)).plan.daily_limit
  ).toBe(0)
  const parsed = getPlanFormSchema(t).safeParse({
    ...values,
    window_timezone: 'Missing/Zone',
  })
  expect(parsed.success).toBe(false)
  if (!parsed.success) {
    expect(
      parsed.error.issues.some((issue) => issue.path[0] === 'window_timezone')
    ).toBe(true)
  }
})
