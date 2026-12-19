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
import type { PriceType, PricingModel, TokenUnit } from '../types'
import {
  getDynamicDisplayGroupRatio,
  getDynamicPricingSummary,
  isUnconfiguredTaskUsageModel,
} from './dynamic-price'
import { isTokenBasedModel } from './model-helpers'
import { withBasePricing } from './plugin-pricing'
import { formatPrice } from './price'

export type TokenPriceOptions = {
  officialUSD?: boolean
  tokenUnit: TokenUnit
  showRechargePrice: boolean
  priceRate: number
  usdExchangeRate: number
  selectedGroup?: string
  now?: Date
}

export type TokenPrices = {
  input?: string
  output?: string
  cacheRead?: string
  cacheWrite?: string
  /** Above one when the price depends on the request; the first tier is shown. */
  tierCount: number
  /** The shown tier is the one in effect at this time of day. */
  isTimePricing: boolean
}

/**
 * Input, output and cache prices of a model billed by tokens alone, formatted
 * for the price table. Null for any other billing (per request, per image,
 * task usage, mixed or unparsed expressions, missing prices): those keep
 * their own price display.
 */
export function getTokenPrices(
  listedModel: PricingModel,
  options: TokenPriceOptions
): TokenPrices | null {
  const model = withBasePricing(listedModel)
  const dynamic = getDynamicPricingSummary(model, {
    officialUSD: options.officialUSD,
    tokenUnit: options.tokenUnit,
    showRechargePrice: options.showRechargePrice,
    priceRate: options.priceRate,
    usdExchangeRate: options.usdExchangeRate,
    now: options.now,
    groupRatioMultiplier: getDynamicDisplayGroupRatio(
      model,
      options.selectedGroup
    ),
  })

  if (dynamic) {
    // Task usage and plugin providers keep their ranges and usage units.
    const billedByTokensAlone =
      !dynamic.isSpecialExpression &&
      !dynamic.isTaskUsage &&
      dynamic.entries.length > 0 &&
      dynamic.entries.every((entry) => entry.unit === 'token')
    if (!billedByTokensAlone) return null

    const prices = new Map(
      dynamic.entries.map((entry) => [entry.field, entry.formatted])
    )
    return {
      input: prices.get('inputPrice'),
      output: prices.get('outputPrice'),
      cacheRead: prices.get('cacheReadPrice'),
      cacheWrite: prices.get('cacheCreatePrice'),
      tierCount: dynamic.tierCount,
      isTimePricing: dynamic.isTimePricing === true,
    }
  }

  if (
    isUnconfiguredTaskUsageModel(model) ||
    !isTokenBasedModel(model) ||
    !Number.isFinite(model.model_ratio)
  ) {
    return null
  }

  const price = (type: PriceType) =>
    formatPrice(
      model,
      type,
      options.tokenUnit,
      options.showRechargePrice,
      options.priceRate,
      options.usdExchangeRate,
      options.selectedGroup,
      true,
      options.officialUSD
    )
  return {
    input: price('input'),
    output: price('output'),
    cacheRead: model.cache_ratio == null ? undefined : price('cache'),
    cacheWrite:
      model.create_cache_ratio == null ? undefined : price('create_cache'),
    tierCount: 1,
    isTimePricing: false,
  }
}
