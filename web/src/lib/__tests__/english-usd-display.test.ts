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
import i18next from 'i18next'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'

import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import {
  formatBillingCurrencyFromUSD,
  formatCurrencyFromUSD,
  formatLocalCurrencyAmount,
  formatQuotaWithCurrency,
  getCurrencyLabel,
} from '../currency'
import { parseQuotaFromDollars, quotaUnitsToDollars } from '../format'
import { mapStatusDataToConfig } from '../status-query'

beforeEach(async () => {
  useSystemConfigStore.getState().setConfig({
    currency: {
      ...DEFAULT_CURRENCY_CONFIG,
      englishUsdDisplayEnabled: true,
      quotaDisplayType: 'CUSTOM',
      customCurrencySymbol: '积分',
    },
  })
  await i18next.changeLanguage('en')
})

afterEach(async () => {
  useSystemConfigStore.setState(useSystemConfigStore.getInitialState(), true)
  await i18next.changeLanguage('en')
})

describe('English USD credit display', () => {
  it('converts balance and usage credits exactly once at 6.8 credits/USD', () => {
    expect(formatCurrencyFromUSD(68)).toBe('$10')
    expect(formatQuotaWithCurrency(34_000_000)).toBe('$10')
    expect(formatBillingCurrencyFromUSD(6.8)).toBe('$1')
    expect(getCurrencyLabel()).toBe('USD')
  })

  it('keeps already-USD official reference prices in USD', () => {
    expect(formatBillingCurrencyFromUSD(8, { officialUSD: true })).toBe('$8')
  })

  it('round-trips an editable USD quota without changing stored credits', () => {
    const units = 34_000_000
    expect(quotaUnitsToDollars(units)).toBeCloseTo(10)
    expect(parseQuotaFromDollars(quotaUnitsToDollars(units))).toBe(units)
  })

  it('retains the configured credit display when switching back to Chinese', async () => {
    await i18next.changeLanguage('zhCN')
    expect(formatCurrencyFromUSD(68)).toContain('68')
    expect(getCurrencyLabel()).toBe('积分')
    expect(quotaUnitsToDollars(34_000_000)).toBe(68)
    await i18next.changeLanguage('en-US')
    expect(formatCurrencyFromUSD(68)).toBe('$10')
  })

  it('never relabels a local-currency payment as USD', () => {
    expect(formatLocalCurrencyAmount(68)).toContain('积分')
    expect(formatLocalCurrencyAmount(68)).toContain('68')
  })

  it('does not alter sites that have not enabled the display setting', () => {
    useSystemConfigStore.getState().setConfig({
      currency: { ...DEFAULT_CURRENCY_CONFIG },
    })
    expect(formatCurrencyFromUSD(68)).toBe('$68')
  })

  it.each(['zhCN', 'zhTW', 'fr', 'ru', 'ja', 'vi', 'invalid-language'])(
    'keeps configured credits for the non-English language %s',
    async (language) => {
      await i18next.changeLanguage(language)
      expect(formatCurrencyFromUSD(68)).toContain('68')
      expect(getCurrencyLabel()).toBe('积分')
    }
  )

  it('requires an explicit boolean in public status', () => {
    expect(
      mapStatusDataToConfig({ english_usd_display_enabled: true }).currency
        ?.englishUsdDisplayEnabled
    ).toBe(true)
    expect(
      mapStatusDataToConfig({ english_usd_display_enabled: 'true' }).currency
        ?.englishUsdDisplayEnabled
    ).toBe(false)
  })
})
