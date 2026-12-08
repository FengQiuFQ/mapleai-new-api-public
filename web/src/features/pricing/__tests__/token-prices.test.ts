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
import { afterEach, beforeEach, describe, expect, it } from 'vitest'

import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import { withListPricing } from '../lib/model-helpers'
import { getTokenPrices, type TokenPriceOptions } from '../lib/token-prices'
import type { PricingModel } from '../types'

function pricingModel(overrides: Partial<PricingModel> = {}): PricingModel {
  return {
    id: 1,
    model_name: 'example-model',
    quota_type: 0,
    model_ratio: 1,
    completion_ratio: 3,
    enable_groups: ['default', 'premium'],
    group_ratio: { default: 1, premium: 3 },
    ...overrides,
  }
}

const standard: TokenPriceOptions = {
  tokenUnit: 'M',
  showRechargePrice: false,
  priceRate: 1,
  usdExchangeRate: 1,
  selectedGroup: 'default',
}

beforeEach(() => {
  useSystemConfigStore
    .getState()
    .setConfig({ currency: { ...DEFAULT_CURRENCY_CONFIG } })
})
afterEach(() => {
  useSystemConfigStore
    .getState()
    .setConfig({ currency: { ...DEFAULT_CURRENCY_CONFIG } })
  localStorage.clear()
})

describe('token prices of a model billed by ratios', () => {
  it('applies the selected group and the recharge rate in both token units, including a free cache read', () => {
    const model = pricingModel({ cache_ratio: 0 })
    const recharge: TokenPriceOptions = {
      ...standard,
      selectedGroup: 'premium',
      showRechargePrice: true,
      priceRate: 3,
      usdExchangeRate: 6,
    }

    expect(getTokenPrices(model, recharge)).toMatchObject({
      input: '$3',
      output: '$9',
      cacheRead: '$0',
    })
    expect(getTokenPrices(model, { ...recharge, tokenUnit: 'K' })).toMatchObject(
      { input: '$0.003', output: '$0.009', cacheRead: '$0' }
    )
  })

  it('leaves out the cache prices a model does not have', () => {
    const prices = getTokenPrices(pricingModel(), standard)

    expect(prices?.cacheRead).toBeUndefined()
    expect(prices?.cacheWrite).toBeUndefined()
  })

  it('prices cache writes when the model has a cache write ratio', () => {
    const prices = getTokenPrices(
      pricingModel({ cache_ratio: 0.1, create_cache_ratio: 1.25 }),
      standard
    )

    expect(prices).toMatchObject({ cacheRead: '$0.2', cacheWrite: '$2.5' })
  })

  it('uses the model-level price when ordinary requests still pay it beside a plugin', () => {
    const prices = getTokenPrices(
      pricingModel({
        model_ratio: 1.5,
        completion_ratio: 4,
        ordinary_pricing: true,
        billing_usage_schema: { seconds: { type: 'number', unit: 'second' } },
        billing_plugin_variants: [
          {
            plugin_key: 'alpha',
            plugin_name: 'Alpha',
            billing_mode: 'tiered_expr',
            billing_expr: '',
            billing_usage_schema: {
              seconds: { type: 'number', unit: 'second' },
            },
          },
        ],
      }),
      standard
    )

    expect(prices).toMatchObject({ input: '$3', output: '$12' })
  })
})

describe('token prices of a model billed by an expression', () => {
  it('applies the selected group, recharge rate and token unit to expression prices', () => {
    const prices = getTokenPrices(
      pricingModel({
        billing_mode: 'tiered_expr',
        billing_expr: 'tier("base", p * 3 + c * 15)',
      }),
      {
        tokenUnit: 'K',
        selectedGroup: 'premium',
        showRechargePrice: true,
        priceRate: 3,
        usdExchangeRate: 6,
      }
    )

    expect(prices).toMatchObject({ input: '$0.0045', output: '$0.0225' })
  })

  it('reads cache read and write prices from the expression', () => {
    const prices = getTokenPrices(
      pricingModel({
        billing_mode: 'tiered_expr',
        billing_expr: 'tier("base", p * 0.15 + c * 0.6 + cr * 0.003 + cc * 0.2)',
      }),
      standard
    )

    expect(prices).toMatchObject({
      input: '$0.15',
      output: '$0.6',
      cacheRead: '$0.003',
      cacheWrite: '$0.2',
    })
  })

  it('keeps the cache read price of an expression that prices nothing else', () => {
    const prices = getTokenPrices(
      pricingModel({
        billing_mode: 'tiered_expr',
        billing_expr: 'tier("base", cr * 0.5)',
      }),
      standard
    )

    expect(prices?.cacheRead).toBe('$0.5')
    expect(prices?.input).toBeUndefined()
    expect(prices?.output).toBeUndefined()
  })

  it('prices the tier in effect at the given time and reports both tiers', () => {
    const model = pricingModel({
      billing_mode: 'tiered_expr',
      billing_expr:
        'hour("Asia/Shanghai") >= 9 && hour("Asia/Shanghai") < 12 ? tier("peak", p * 3 + c * 9) : tier("off_peak", p * 1.5 + c * 4.5)',
    })

    const offPeak = getTokenPrices(model, {
      ...standard,
      now: new Date('2026-09-07T08:59:59+08:00'),
    })
    const peak = getTokenPrices(model, {
      ...standard,
      now: new Date('2026-09-07T09:00:00+08:00'),
    })

    expect(offPeak).toMatchObject({
      input: '$1.5',
      isTimePricing: true,
      tierCount: 2,
    })
    expect(peak).toMatchObject({ input: '$3', isTimePricing: true })
  })
})

describe('list price', () => {
  it.each(['default', 'premium', 'all'])(
    'stays at the ratio-1 price of a ratio model when the %s group is selected',
    (selectedGroup) => {
      const model = pricingModel({ cache_ratio: 0.1 })

      const list = getTokenPrices(withListPricing(model), {
        ...standard,
        selectedGroup,
      })

      expect(list).toMatchObject({
        input: '$2',
        output: '$6',
        cacheRead: '$0.2',
      })
    }
  )

  it('stays at the ratio-1 price of an expression model while the paid price follows the group', () => {
    const model = pricingModel({
      billing_mode: 'tiered_expr',
      billing_expr: 'tier("base", p * 3 + c * 15)',
    })
    const premium = { ...standard, selectedGroup: 'premium' }

    expect(getTokenPrices(model, premium)).toMatchObject({
      input: '$9',
      output: '$45',
    })
    expect(getTokenPrices(withListPricing(model), premium)).toMatchObject({
      input: '$3',
      output: '$15',
    })
  })
})

describe('models that are not billed by tokens alone', () => {
  it.each<[string, Partial<PricingModel>]>([
    ['a per-request price', { quota_type: 1, model_price: 0.4 }],
    [
      'a fixed price expression',
      { billing_mode: 'tiered_expr', billing_expr: 'tier("request", fixed(0.01))' },
    ],
    [
      'a token or per-request expression',
      {
        billing_mode: 'tiered_expr',
        billing_expr:
          'len < 1000 ? tier("free", fixed(0)) : tier("tokens", p * 2 + c * 8)',
      },
    ],
    [
      'task usage pricing',
      {
        billing_mode: 'tiered_expr',
        billing_expr: 'tier("base", u("seconds") * 0.4)',
        billing_usage_schema: { seconds: { type: 'number', unit: 'second' } },
      },
    ],
    [
      'task usage without a configured price',
      { billing_usage_schema: { seconds: { type: 'number', unit: 'second' } } },
    ],
    [
      'an expression that cannot be parsed into tiers',
      {
        billing_mode: 'tiered_expr',
        billing_expr:
          'u("seconds") > 30 ? tier("long", u("seconds") * 0.3) : tier("short", u("seconds") * 0.4)',
        billing_usage_schema: { seconds: { type: 'number', unit: 'second' } },
      },
    ],
    [
      'plugin providers with prices of their own',
      {
        billing_plugin_variants: [
          {
            plugin_key: 'alpha',
            plugin_name: 'Alpha',
            billing_mode: 'tiered_expr',
            billing_expr: 'tier("base", p * 1 + c * 2 + cr * 0.5)',
            billing_usage_schema: {},
          },
        ],
      },
    ],
    ['a token model without a ratio', { model_ratio: undefined }],
  ])('returns no token prices for %s', (_, overrides) => {
    expect(getTokenPrices(pricingModel(overrides), standard)).toBeNull()
  })
})
