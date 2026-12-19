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
import { afterEach, describe, expect, it } from 'vitest'

import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import {
  formatRealMultiplier,
  formatDisplayMultiplier,
  getDisplayMultiplier,
  getRealMultiplier,
} from '../lib/real-multiplier'

afterEach(async () => {
  useSystemConfigStore.setState(useSystemConfigStore.getInitialState(), true)
  await i18next.changeLanguage('en')
})

it('converts only overseas display multipliers in the enabled English interface', async () => {
  useSystemConfigStore.getState().setConfig({
    currency: { ...DEFAULT_CURRENCY_CONFIG, englishUsdDisplayEnabled: true },
  })
  expect(getDisplayMultiplier({ vendor_name: 'OpenAI' }, 0.068)).toBeCloseTo(
    0.01
  )
  expect(getDisplayMultiplier({ vendor_icon: 'Claude.Color' }, 0)).toBe(0)
  expect(getDisplayMultiplier({ vendor_name: 'DeepSeek' }, 0.3)).toBe(0.3)
  expect(getDisplayMultiplier({}, 0.3)).toBe(0.3)
  expect(
    formatDisplayMultiplier({ vendor_name: 'DeepSeek' }, 0.1234567, 'en')
  ).toBe('0.1234567x')
  await i18next.changeLanguage('zhCN')
  expect(getDisplayMultiplier({ vendor_name: 'OpenAI' }, 0.068)).toBe(0.068)
  expect(
    formatDisplayMultiplier({ vendor_name: 'OpenAI' }, 0.1234567, 'zh-CN')
  ).toBe('0.1234567x')
})

describe('getRealMultiplier', () => {
  it('divides a dollar-priced vendor’s multiplier by the exchange rate', () => {
    expect(getRealMultiplier({ vendor_name: 'OpenAI' }, 0.068)).toBeCloseTo(
      0.01
    )
  })

  it('recognises a dollar-priced vendor by its icon when the name is custom', () => {
    expect(
      getRealMultiplier(
        { vendor_name: 'Claude 特价', vendor_icon: 'Claude.Color' },
        0.68
      )
    ).toBeCloseTo(0.1)
  })

  it('keeps the multiplier of a vendor that lists its official yuan price', () => {
    expect(
      getRealMultiplier(
        { vendor_name: 'DeepSeek', vendor_icon: 'DeepSeek.Color' },
        0.3
      )
    ).toBe(0.3)
  })

  it('keeps the multiplier when the model has no vendor', () => {
    expect(getRealMultiplier({}, 0.5)).toBe(0.5)
  })
})

describe('formatRealMultiplier', () => {
  it('writes a multiplier with an x suffix', () => {
    expect(formatRealMultiplier(0.3, 'zh-CN')).toBe('0.3x')
  })

  it('keeps three significant digits of a small multiplier', () => {
    expect(formatRealMultiplier(0.05 / 6.8, 'en')).toBe('0.00735x')
  })

  it('uses the decimal separator of the locale', () => {
    expect(formatRealMultiplier(0.00735, 'fr')).toBe('0,00735x')
  })
})
