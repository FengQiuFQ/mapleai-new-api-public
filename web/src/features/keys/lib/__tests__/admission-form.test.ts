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
import { afterEach, describe, expect, test } from 'vitest'

import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
  type CurrencyDisplayType,
} from '@/stores/system-config-store'

import { DEFAULT_TOKEN_ADMISSION_POLICY, type ApiKey } from '../../types'
import {
  getApiKeyFormDefaultValues,
  getApiKeyFormSchema,
  transformApiKeyToFormDefaults,
  transformFormDataToPayload,
} from '../api-key-form'

const t = ((key: string) => key) as TFunction

const storedKey: ApiKey = {
  id: 1,
  name: 'production',
  key: '',
  status: 1,
  remain_quota: 0,
  used_quota: 0,
  unlimited_quota: true,
  expired_time: -1,
  created_time: 1,
  accessed_time: 0,
  group: 'default',
  auto_groups: [],
  cross_group_retry: false,
  model_limits_enabled: false,
  model_limits: '',
  allow_ips: '',
  allow_user_quota_query: true,
}

function formValues() {
  return { ...getApiKeyFormDefaultValues(false), name: 'production' }
}

function setCurrency(quotaDisplayType: CurrencyDisplayType) {
  useSystemConfigStore.getState().setConfig({
    currency: {
      ...DEFAULT_CURRENCY_CONFIG,
      quotaDisplayType,
      quotaPerUnit: 1000,
      usdExchangeRate: 7,
      customCurrencyExchangeRate: 3,
    },
  })
}

afterEach(() => {
  useSystemConfigStore.getState().setConfig({
    currency: { ...DEFAULT_CURRENCY_CONFIG },
  })
})

describe('API key admission form', () => {
  test('new and legacy keys disable every limit without sharing nested defaults', () => {
    const first = formValues()
    const second = formValues()
    expect(transformFormDataToPayload(first).admission).toEqual(
      DEFAULT_TOKEN_ADMISSION_POLICY
    )
    expect(
      transformFormDataToPayload(transformApiKeyToFormDefaults(storedKey))
        .admission
    ).toEqual(DEFAULT_TOKEN_ADMISSION_POLICY)
    first.admission.concurrency_limit = 2
    expect(second.admission.concurrency_limit).toBe(0)
  })

  test.each(['USD', 'CNY', 'CUSTOM', 'TOKENS'] as const)(
    'editing and saving preserves settled quota units in %s display',
    (currency) => {
      setCurrency(currency)
      const admission = {
        ...DEFAULT_TOKEN_ADMISSION_POLICY,
        concurrency_limit: 8,
        queue_max_waiting: 20,
        queue_timeout_seconds: 90,
        requests_per_minute: 120,
        quota_5h: 1234567,
        quota_1d: Number.MAX_SAFE_INTEGER,
        quota_7d: Number.MAX_SAFE_INTEGER - 1,
        ip_blacklist: '192.0.2.1\n2001:db8::/32',
        auto_block_datacenter_ips: true,
      }
      const values = transformApiKeyToFormDefaults({ ...storedKey, admission })

      expect(getApiKeyFormSchema(t).safeParse(values).success).toBe(true)
      expect(transformFormDataToPayload(values).admission).toEqual(admission)
    }
  )

  test.each([
    ['USD', 2, 2000],
    ['CNY', 14, 2000],
    ['CUSTOM', 6, 2000],
    ['TOKENS', 2000, 2000],
  ] as const)(
    'new spending amount uses %s display conversion',
    (currency, amount, units) => {
      setCurrency(currency)
      const values = formValues()
      values.admission.quota_5h_dollars = amount
      values.admission.quota_1d_dollars = amount
      values.admission.quota_7d_dollars = amount

      expect(getApiKeyFormSchema(t).safeParse(values).success).toBe(true)
      expect(transformFormDataToPayload(values).admission).toMatchObject({
        quota_5h: units,
        quota_1d: units,
        quota_7d: units,
      })
    }
  )

  test('queuing requires concurrency and a timeout even on an unlimited key', () => {
    const values = formValues()
    values.admission.queue_max_waiting = 2
    const result = getApiKeyFormSchema(t).safeParse(values)

    expect(result.success).toBe(false)
    if (result.success) return
    expect(result.error.issues.map((issue) => issue.path)).toEqual(
      expect.arrayContaining([
        ['admission', 'concurrency_limit'],
        ['admission', 'queue_timeout_seconds'],
      ])
    )
  })

  test('disabled queuing clears its stale timeout in the payload', () => {
    const values = formValues()
    values.admission.queue_timeout_seconds = 30

    expect(getApiKeyFormSchema(t).safeParse(values).success).toBe(true)
    expect(
      transformFormDataToPayload(values).admission?.queue_timeout_seconds
    ).toBe(0)
  })

  test.each([
    ['concurrency_limit', -1],
    ['concurrency_limit', 1001],
    ['concurrency_limit', 1.5],
    ['queue_max_waiting', 1001],
    ['queue_timeout_seconds', 301],
    ['requests_per_minute', 1000001],
    ['requests_per_minute', Number.POSITIVE_INFINITY],
    ['quota_5h_dollars', -1],
    ['quota_1d_dollars', Number.POSITIVE_INFINITY],
    ['quota_7d_dollars', Number.MAX_SAFE_INTEGER],
    ['quota_5h_dollars', 0.00000001],
  ] as const)(
    'rejects admission %s outside its supported range (%s)',
    (field, value) => {
      const values = formValues()
      values.admission[field] = value
      expect(getApiKeyFormSchema(t).safeParse(values).success).toBe(false)
    }
  )

  test('IP blacklist applies its byte and entry limits before submission', () => {
    const values = formValues()
    values.admission.ip_blacklist = '192.0.2.1\n2001:db8::/32'
    expect(getApiKeyFormSchema(t).safeParse(values).success).toBe(true)
    values.admission.ip_blacklist = 'é'.repeat(32769)
    expect(getApiKeyFormSchema(t).safeParse(values).success).toBe(false)
    values.admission.ip_blacklist = Array.from(
      { length: 2049 },
      () => '192.0.2.1'
    ).join(',')
    expect(getApiKeyFormSchema(t).safeParse(values).success).toBe(false)
  })
})
