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
import type { PricingModel } from '@/features/pricing/types'
import { isEnglishUSDDisplay, SITE_CREDITS_PER_USD } from '@/lib/currency'

/**
 * Yuan per US dollar for comparing an official dollar price with what a yuan
 * top-up buys. The site's own exchange-rate setting stays at 1 because credit
 * is sold at par, so the reference rate lives here.
 */
export const OFFICIAL_USD_CNY_RATE = SITE_CREDITS_PER_USD

/**
 * Vendors whose official API is priced in US dollars, matched in lower case
 * against the vendor name and the vendor icon id. Any other vendor is taken to
 * list its official yuan price, which can only understate a discount.
 */
const USD_PRICED_VENDORS = new Set([
  'openai',
  'anthropic',
  'claude',
  'google',
  'gemini',
  'xai',
  'grok',
  'meta',
  'mistral',
  'cohere',
  'perplexity',
  'amazon',
  'aws',
  'microsoft',
  'azure',
  'nvidia',
])

export function isUSDPriceModel(
  model: Pick<PricingModel, 'vendor_name' | 'vendor_icon'>
): boolean {
  const names = [model.vendor_name, model.vendor_icon?.split('.')[0]]
  return names.some(
    (name) => !!name && USD_PRICED_VENDORS.has(name.trim().toLowerCase())
  )
}

export function getDisplayMultiplier(
  model: Pick<PricingModel, 'vendor_name' | 'vendor_icon'>,
  multiplier: number
): number {
  if (!isEnglishUSDDisplay() || !isUSDPriceModel(model)) return multiplier
  return Number(getRealMultiplier(model, multiplier).toPrecision(6))
}

export function formatDisplayMultiplier(
  model: Pick<PricingModel, 'vendor_name' | 'vendor_icon'>,
  multiplier: number,
  locale: Intl.LocalesArgument
): string {
  const display = getDisplayMultiplier(model, multiplier)
  return display === multiplier
    ? `${multiplier}x`
    : formatRealMultiplier(display, locale)
}

/** Multiplier against the official price, with both prices in the same currency. */
export function getRealMultiplier(
  model: Pick<PricingModel, 'vendor_name' | 'vendor_icon'>,
  multiplier: number
): number {
  return isUSDPriceModel(model)
    ? multiplier / OFFICIAL_USD_CNY_RATE
    : multiplier
}

/**
 * A real multiplier as the price table writes it, such as 0.00735x. Three
 * significant digits keep small values exact enough to check by hand
 * (0.05 ÷ 6.8 = 0.00735…), which the fixed fraction digits of `formatNumber`
 * cannot.
 */
export function formatRealMultiplier(
  value: number,
  locale: Intl.LocalesArgument
): string {
  const digits = new Intl.NumberFormat(locale, { maximumSignificantDigits: 3 })
  return `${digits.format(value)}x`
}
