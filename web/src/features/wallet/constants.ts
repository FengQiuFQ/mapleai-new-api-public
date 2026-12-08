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
// ============================================================================
// Wallet Constants
// ============================================================================

/**
 * Default preset amount multipliers
 * Used to generate quick select amounts based on minimum topup
 */
export const DEFAULT_PRESET_MULTIPLIERS = [1, 5, 10, 30, 50, 100, 300, 500]

/**
 * Payment method types
 */
export const PAYMENT_TYPES = {
  ALIPAY: 'alipay',
  WECHAT: 'wxpay',
  USDT: 'usdt',
  STRIPE: 'stripe',
  CREEM: 'creem',
  WAFFO: 'waffo',
  WAFFO_PANCAKE: 'waffo_pancake',
} as const

/**
 * Default payment type
 */
export const DEFAULT_PAYMENT_TYPE = PAYMENT_TYPES.ALIPAY

/**
 * Payment icon colours. Every method draws in the surrounding text colour:
 * the interface keeps its icons monochrome.
 */
export const PAYMENT_ICON_COLORS = {
  [PAYMENT_TYPES.ALIPAY]: 'currentColor',
  [PAYMENT_TYPES.WECHAT]: 'currentColor',
  [PAYMENT_TYPES.USDT]: 'currentColor',
  [PAYMENT_TYPES.STRIPE]: 'currentColor',
  [PAYMENT_TYPES.CREEM]: 'currentColor',
  [PAYMENT_TYPES.WAFFO]: 'currentColor',
  [PAYMENT_TYPES.WAFFO_PANCAKE]: 'currentColor',
} as const

/**
 * Default discount rate (no discount)
 */
export const DEFAULT_DISCOUNT_RATE = 1.0

/**
 * Default minimum topup amount
 */
export const DEFAULT_MIN_TOPUP = 1

/** Parts of the wallet page that the sidebar and other links can open */
export const WALLET_SECTION = {
  TOPUP: 'topup',
  REDEEM: 'redeem',
  BILLING: 'billing',
} as const

export type WalletSection = (typeof WALLET_SECTION)[keyof typeof WALLET_SECTION]

export const WALLET_SECTIONS = Object.values(WALLET_SECTION)
