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

import dayjs from '@/lib/dayjs'
import { parseQuotaFromDollars, quotaUnitsToDollars } from '@/lib/format'

import { DEFAULT_GROUP } from '../constants'
import {
  DEFAULT_TOKEN_ADMISSION_POLICY,
  type ApiKey,
  type ApiKeyFormData,
  type TokenAdmissionPolicy,
} from '../types'

const ADMISSION_QUOTA_WINDOWS = ['5h', '1d', '7d'] as const

function resolveAdmissionQuota(amount: number, original: number): number {
  // Preserve an unchanged stored integer when display currency conversion
  // would otherwise lose precision near the supported quota boundary.
  if (amount === quotaUnitsToDollars(original)) return original
  return parseQuotaFromDollars(amount)
}

// ============================================================================
// Form Schema
// ============================================================================

export function getApiKeyFormSchema(t: TFunction, maxAutoGroups = 5) {
  const autoGroupLimit =
    Number.isInteger(maxAutoGroups) && maxAutoGroups > 0 ? maxAutoGroups : 5

  return z
    .object({
      name: z.string().trim().min(1, t('Please enter a name')),
      remain_quota_dollars: z.number().optional(),
      expired_time: z.date().nullable(),
      unlimited_quota: z.boolean(),
      model_limits: z.array(z.string()),
      allow_ips: z.string().optional(),
      allow_user_quota_query: z.boolean(),
      group: z.string().optional(),
      auto_groups_mode: z.enum(['inherit', 'custom']),
      auto_groups: z.array(z.string()),
      cross_group_retry: z.boolean().optional(),
      tokenCount: z.number().int().min(1).max(100).optional(),
      admission: z.object({
        concurrency_limit: z.number().int().min(0).max(1000),
        queue_max_waiting: z.number().int().min(0).max(1000),
        queue_timeout_seconds: z.number().int().min(0).max(300),
        requests_per_minute: z.number().int().min(0).max(1000000),
        quota_5h: z.number().int().min(0).max(Number.MAX_SAFE_INTEGER),
        quota_1d: z.number().int().min(0).max(Number.MAX_SAFE_INTEGER),
        quota_7d: z.number().int().min(0).max(Number.MAX_SAFE_INTEGER),
        quota_5h_dollars: z.number().min(0),
        quota_1d_dollars: z.number().min(0),
        quota_7d_dollars: z.number().min(0),
        ip_blacklist: z
          .string()
          .refine(
            (value) =>
              new TextEncoder().encode(value).length <= 65536 &&
              value.split(/[\n\r,]+/).filter(Boolean).length <= 2048,
            t('IP blacklist supports at most 2048 entries and 65536 bytes')
          ),
        auto_block_datacenter_ips: z.boolean(),
      }),
    })
    .superRefine((data, ctx) => {
      if (data.admission.queue_max_waiting > 0) {
        if (data.admission.concurrency_limit === 0) {
          ctx.addIssue({
            code: 'custom',
            path: ['admission', 'concurrency_limit'],
            message: t('Set a concurrency limit before enabling the queue'),
          })
        }
        if (data.admission.queue_timeout_seconds === 0) {
          ctx.addIssue({
            code: 'custom',
            path: ['admission', 'queue_timeout_seconds'],
            message: t('Set a queue timeout greater than zero'),
          })
        }
      }

      for (const window of ADMISSION_QUOTA_WINDOWS) {
        const amount = data.admission[`quota_${window}_dollars`]
        const quota = resolveAdmissionQuota(
          amount,
          data.admission[`quota_${window}`]
        )
        if (
          !Number.isSafeInteger(quota) ||
          quota < 0 ||
          (amount > 0 && quota === 0)
        ) {
          ctx.addIssue({
            code: 'custom',
            path: ['admission', `quota_${window}_dollars`],
            message: t('Spending limit is outside the supported quota range'),
          })
        }
      }

      if (data.group === 'auto') {
        if (
          data.auto_groups_mode === 'custom' &&
          data.auto_groups.length === 0
        ) {
          ctx.addIssue({
            code: 'custom',
            path: ['auto_groups'],
            message: t(
              'Select at least one Auto group or restore global Auto.'
            ),
          })
        }

        if (data.auto_groups.length > autoGroupLimit) {
          ctx.addIssue({
            code: 'custom',
            path: ['auto_groups'],
            message: t('Select at most {{max}} Auto groups', {
              max: autoGroupLimit,
            }),
          })
        }

        if (new Set(data.auto_groups).size !== data.auto_groups.length) {
          ctx.addIssue({
            code: 'custom',
            path: ['auto_groups'],
            message: t('Auto groups must not contain duplicates'),
          })
        }
      }

      if (data.unlimited_quota) {
        return
      }

      if (
        data.remain_quota_dollars === undefined ||
        data.remain_quota_dollars < 0
      ) {
        ctx.addIssue({
          code: 'custom',
          path: ['remain_quota_dollars'],
          message: t('Quota must be zero or greater'),
        })
      }
    })
}

export type ApiKeyFormValues = z.infer<ReturnType<typeof getApiKeyFormSchema>>

// ============================================================================
// Form Defaults
// ============================================================================

export const API_KEY_FORM_DEFAULT_VALUES: ApiKeyFormValues = {
  name: '',
  remain_quota_dollars: 10,
  expired_time: null,
  unlimited_quota: true,
  model_limits: [],
  allow_ips: '',
  allow_user_quota_query: true,
  group: DEFAULT_GROUP,
  auto_groups_mode: 'inherit',
  auto_groups: [],
  cross_group_retry: true,
  tokenCount: 1,
  admission: {
    ...DEFAULT_TOKEN_ADMISSION_POLICY,
    quota_5h_dollars: 0,
    quota_1d_dollars: 0,
    quota_7d_dollars: 0,
  },
}

export function getApiKeyFormDefaultValues(
  defaultUseAutoGroup: boolean
): ApiKeyFormValues {
  return {
    ...API_KEY_FORM_DEFAULT_VALUES,
    group: defaultUseAutoGroup ? 'auto' : DEFAULT_GROUP,
    auto_groups_mode: 'inherit',
    auto_groups: [],
    cross_group_retry: defaultUseAutoGroup,
    admission: { ...API_KEY_FORM_DEFAULT_VALUES.admission },
  }
}

// ============================================================================
// Expiry
// ============================================================================

/**
 * Expiry picked with a quick preset. A key that still has time left is
 * extended from its current expiry; a new, non-expiring or already expired key
 * gets the days counted from now.
 */
export function getPresetExpiry(
  days: number,
  now: number,
  currentExpiry: Date | null
): Date {
  const base =
    currentExpiry && currentExpiry.getTime() > now
      ? currentExpiry.getTime()
      : now
  return dayjs(base).add(days, 'day').toDate()
}

// ============================================================================
// Form Data Transformation
// ============================================================================

/**
 * Transform form data to API payload
 */
export function transformFormDataToPayload(
  data: ApiKeyFormValues
): ApiKeyFormData {
  return {
    name: data.name,
    remain_quota: data.unlimited_quota
      ? 0
      : parseQuotaFromDollars(data.remain_quota_dollars || 0),
    expired_time: data.expired_time
      ? Math.floor(data.expired_time.getTime() / 1000)
      : -1,
    unlimited_quota: data.unlimited_quota,
    model_limits_enabled: data.model_limits.length > 0,
    model_limits: data.model_limits.join(','),
    allow_ips: data.allow_ips || '',
    allow_user_quota_query: data.allow_user_quota_query,
    group: data.group || '',
    auto_groups:
      data.group === 'auto' && data.auto_groups_mode === 'custom'
        ? data.auto_groups
        : [],
    cross_group_retry: data.group === 'auto' ? !!data.cross_group_retry : false,
    admission: {
      concurrency_limit: data.admission.concurrency_limit,
      queue_max_waiting: data.admission.queue_max_waiting,
      queue_timeout_seconds:
        data.admission.queue_max_waiting > 0
          ? data.admission.queue_timeout_seconds
          : 0,
      requests_per_minute: data.admission.requests_per_minute,
      quota_5h: resolveAdmissionQuota(
        data.admission.quota_5h_dollars,
        data.admission.quota_5h
      ),
      quota_1d: resolveAdmissionQuota(
        data.admission.quota_1d_dollars,
        data.admission.quota_1d
      ),
      quota_7d: resolveAdmissionQuota(
        data.admission.quota_7d_dollars,
        data.admission.quota_7d
      ),
      ip_blacklist: data.admission.ip_blacklist,
      auto_block_datacenter_ips: data.admission.auto_block_datacenter_ips,
    },
  }
}

/**
 * Transform API key data to form defaults
 */
export function transformApiKeyToFormDefaults(
  apiKey: ApiKey,
  availableAutoGroups: string[] = [],
  maxAutoGroups = 5
): ApiKeyFormValues {
  const availableSet = new Set(availableAutoGroups)
  const storedAutoGroups = apiKey.auto_groups ?? []
  const autoGroups = storedAutoGroups
    .filter((group) => availableSet.has(group))
    .slice(0, Math.max(0, maxAutoGroups))
  const autoGroupsMode = storedAutoGroups.length > 0 ? 'custom' : 'inherit'
  const admission: TokenAdmissionPolicy = {
    ...DEFAULT_TOKEN_ADMISSION_POLICY,
    ...apiKey.admission,
  }

  return {
    name: apiKey.name,
    remain_quota_dollars: apiKey.unlimited_quota
      ? 0
      : quotaUnitsToDollars(apiKey.remain_quota),
    expired_time:
      apiKey.expired_time > 0 ? new Date(apiKey.expired_time * 1000) : null,
    unlimited_quota: apiKey.unlimited_quota,
    model_limits: apiKey.model_limits
      ? apiKey.model_limits.split(',').filter(Boolean)
      : [],
    allow_ips: apiKey.allow_ips || '',
    allow_user_quota_query: !!apiKey.allow_user_quota_query,
    group: apiKey.group || DEFAULT_GROUP,
    auto_groups_mode: autoGroupsMode,
    auto_groups: autoGroups,
    cross_group_retry: !!apiKey.cross_group_retry,
    tokenCount: 1,
    admission: {
      ...admission,
      quota_5h_dollars: quotaUnitsToDollars(admission.quota_5h),
      quota_1d_dollars: quotaUnitsToDollars(admission.quota_1d),
      quota_7d_dollars: quotaUnitsToDollars(admission.quota_7d),
    },
  }
}
