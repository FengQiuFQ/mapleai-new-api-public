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
import { z } from 'zod'

import { parseQuotaFromDollars, quotaUnitsToDollars } from '@/lib/format'

import type { SubscriptionPlan, PlanPayload } from '../types'

export function getPlanFormSchema(t: TFunction) {
  return z
    .object({
      title: z.string().min(1, t('Please enter plan title')),
      subtitle: z.string().optional(),
      price_amount: z.coerce.number().min(0, t('Please enter amount')),
      duration_unit: z.enum(['year', 'month', 'day', 'hour', 'custom']),
      duration_value: z.coerce.number().min(1),
      custom_seconds: z.coerce.number().min(0).optional(),
      quota_reset_period: z.enum([
        'never',
        'daily',
        'weekly',
        'monthly',
        'custom',
      ]),
      quota_reset_custom_seconds: z.coerce.number().min(0).optional(),
      enabled: z.boolean(),
      sort_order: z.coerce.number(),
      allow_balance_pay: z.boolean(),
      allow_wallet_overflow: z.boolean(),
      max_purchase_per_user: z.coerce.number().min(0),
      total_amount: z.coerce.number().min(0),
      group_name: z.string().max(64),
      daily_limit: z.number().int().min(0).max(Number.MAX_SAFE_INTEGER),
      weekly_limit: z.number().int().min(0).max(Number.MAX_SAFE_INTEGER),
      monthly_limit: z.number().int().min(0).max(Number.MAX_SAFE_INTEGER),
      daily_limit_dollars: z.string(),
      weekly_limit_dollars: z.string(),
      monthly_limit_dollars: z.string(),
      daily_reset_mode: z.enum(['calendar', 'anchored_24h']),
      window_timezone: z
        .string()
        .trim()
        .min(1)
        .max(64)
        .refine((value) => {
          try {
            new Intl.DateTimeFormat('en', { timeZone: value }).format()
            return true
          } catch {
            return false
          }
        }, t('Invalid timezone')),
      upgrade_group: z.string().optional(),
      downgrade_group: z.string().optional(),
      stripe_price_id: z.string().optional(),
      creem_product_id: z.string().optional(),
      waffo_pancake_product_id: z.string().optional(),
    })
    .superRefine((values, context) => {
      for (const name of [
        'daily_limit',
        'weekly_limit',
        'monthly_limit',
      ] as const) {
        const draftName = `${name}_dollars` as const
        const draft = values[draftName]
        if (draft === String(quotaUnitsToDollars(values[name]))) continue
        const amount = Number(draft)
        const quota = parseQuotaFromDollars(amount)
        if (
          !/^\d+(\.\d+)?$/.test(draft) ||
          !Number.isFinite(amount) ||
          !Number.isSafeInteger(quota) ||
          quota < 0 ||
          (amount > 0 && quota <= 0)
        ) {
          context.addIssue({
            code: 'custom',
            path: [draftName],
            message: t(
              'Enter an amount that represents at least one quota unit, or zero for no limit'
            ),
          })
        }
      }
    })
}

export type PlanFormValues = z.infer<ReturnType<typeof getPlanFormSchema>>

export const PLAN_FORM_DEFAULTS: PlanFormValues = {
  title: '',
  subtitle: '',
  price_amount: 0,
  duration_unit: 'month',
  duration_value: 1,
  custom_seconds: 0,
  quota_reset_period: 'never',
  quota_reset_custom_seconds: 0,
  enabled: true,
  sort_order: 0,
  allow_balance_pay: true,
  allow_wallet_overflow: true,
  max_purchase_per_user: 0,
  total_amount: 0,
  group_name: '',
  daily_limit: 0,
  weekly_limit: 0,
  monthly_limit: 0,
  daily_limit_dollars: '0',
  weekly_limit_dollars: '0',
  monthly_limit_dollars: '0',
  daily_reset_mode: 'calendar',
  window_timezone: 'UTC',
  upgrade_group: '',
  downgrade_group: '',
  stripe_price_id: '',
  creem_product_id: '',
  waffo_pancake_product_id: '',
}

export function planToFormValues(plan: SubscriptionPlan): PlanFormValues {
  return {
    title: plan.title || '',
    subtitle: plan.subtitle || '',
    price_amount: Number(plan.price_amount || 0),
    duration_unit: plan.duration_unit || 'month',
    duration_value: Number(plan.duration_value || 1),
    custom_seconds: Number(plan.custom_seconds || 0),
    quota_reset_period: plan.quota_reset_period || 'never',
    quota_reset_custom_seconds: Number(plan.quota_reset_custom_seconds || 0),
    enabled: plan.enabled !== false,
    sort_order: Number(plan.sort_order || 0),
    allow_balance_pay: plan.allow_balance_pay !== false,
    allow_wallet_overflow: plan.allow_wallet_overflow !== false,
    max_purchase_per_user: Number(plan.max_purchase_per_user || 0),
    total_amount: quotaUnitsToDollars(Number(plan.total_amount || 0)),
    group_name: plan.group_name || '',
    daily_limit: plan.daily_limit || 0,
    weekly_limit: plan.weekly_limit || 0,
    monthly_limit: plan.monthly_limit || 0,
    daily_limit_dollars: String(quotaUnitsToDollars(plan.daily_limit || 0)),
    weekly_limit_dollars: String(quotaUnitsToDollars(plan.weekly_limit || 0)),
    monthly_limit_dollars: String(quotaUnitsToDollars(plan.monthly_limit || 0)),
    daily_reset_mode: plan.daily_reset_mode || 'calendar',
    window_timezone: plan.window_timezone || 'UTC',
    upgrade_group: plan.upgrade_group || '',
    downgrade_group: plan.downgrade_group || '',
    stripe_price_id: plan.stripe_price_id || '',
    creem_product_id: plan.creem_product_id || '',
    waffo_pancake_product_id: plan.waffo_pancake_product_id || '',
  }
}

export function formValuesToPlanPayload(values: PlanFormValues): PlanPayload {
  const {
    daily_limit_dollars,
    weekly_limit_dollars,
    monthly_limit_dollars,
    ...planValues
  } = values
  const windowQuota = (units: number, draft: string) =>
    draft === String(quotaUnitsToDollars(units))
      ? units
      : parseQuotaFromDollars(Number(draft))
  return {
    plan: {
      ...planValues,
      daily_limit: windowQuota(values.daily_limit, daily_limit_dollars),
      weekly_limit: windowQuota(values.weekly_limit, weekly_limit_dollars),
      monthly_limit: windowQuota(values.monthly_limit, monthly_limit_dollars),
      price_amount: Number(values.price_amount || 0),
      currency: 'USD',
      duration_value: Number(values.duration_value || 0),
      custom_seconds: Number(values.custom_seconds || 0),
      quota_reset_period: values.quota_reset_period || 'never',
      quota_reset_custom_seconds:
        values.quota_reset_period === 'custom'
          ? Number(values.quota_reset_custom_seconds || 0)
          : 0,
      sort_order: Number(values.sort_order || 0),
      max_purchase_per_user: Number(values.max_purchase_per_user || 0),
      total_amount: parseQuotaFromDollars(Number(values.total_amount || 0)),
      upgrade_group: values.upgrade_group || '',
      downgrade_group: values.downgrade_group || '',
    },
  }
}
