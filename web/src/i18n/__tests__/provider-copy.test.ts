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
import { createInstance } from 'i18next'
import { expect, test } from 'vitest'

import en from '../locales/en.json'
import fr from '../locales/fr.json'
import ja from '../locales/ja.json'
import ru from '../locales/ru.json'
import vi from '../locales/vi.json'
import zhTW from '../locales/zh-TW.json'
import zhCN from '../locales/zh.json'

const resources = { en, zhCN, zhTW, fr, ru, ja, vi }

test('key limits and subsite controls have localized copy in every interface language', async () => {
  const instance = createInstance()
  await instance.init({
    resources,
    fallbackLng: false,
    keySeparator: false,
    nsSeparator: false,
  })
  for (const [language, resource] of Object.entries(resources)) {
    await instance.changeLanguage(language)
    for (const key of [
      'Concurrent requests',
      'Queued requests',
      'Queue timeout (seconds)',
      '5-hour spending limit ({{currency}})',
      '24-hour spending limit ({{currency}})',
      '7-day spending limit ({{currency}})',
      'Custom key (optional)',
      'Leave empty for a securely generated key. Custom keys apply to one key only.',
      'My subsite',
      'Subsite management',
      'Create subsite',
      'Distribution groups',
      'Brand settings',
      'Subsite policy',
      'Commission freeze days',
      'Wholesale floor multiplier',
      'User rate multiplier',
      'Automatically disabled',
      'Allow owner settings',
      'TXT ownership proof',
    ]) {
      expect(
        Object.hasOwn(resource.translation, key),
        `${language}: ${key}`
      ).toBe(true)
      expect(instance.exists(key), `${language}: ${key}`).toBe(true)
      const translated = instance.t(key, { currency: 'USD' })
      expect(translated).not.toBe('')
      expect(translated).not.toContain('{{currency}}')
      if (language !== 'en') {
        expect(translated, `${language}: ${key}`).not.toBe(
          key.replace('{{currency}}', 'USD')
        )
      }
    }
  }
})

test('provider and channel copy resolves from every supported language resource', async () => {
  const instance = createInstance()
  await instance.init({
    resources,
    fallbackLng: 'en',
    keySeparator: false,
    nsSeparator: false,
  })
  for (const [language, resource] of Object.entries(resources)) {
    await instance.changeLanguage(language)
    for (const key of [
      'Domestic models',
      'Give your key a name and choose a route to get started.',
      'My API key',
      'Smart routing',
      'More settings',
      'Quota, IP, models and expiration',
      'Channel status',
      'Measured on live requests',
      'Refresh channel status',
      'No data is different from an outage.',
      '{{count}} time windows',
      '{{count}} requests',
    ]) {
      expect(
        Object.hasOwn(resource.translation, key),
        `${language}: ${key}`
      ).toBe(true)
      expect(instance.t(key, { count: 24 })).not.toBe('')
    }
  }
})

test('channel identification controls resolve from the active translation namespace', async () => {
  const instance = createInstance()
  await instance.init({
    resources,
    fallbackLng: false,
    keySeparator: false,
    nsSeparator: false,
  })
  for (const [language, resource] of Object.entries(resources)) {
    await instance.changeLanguage(language)
    for (const key of [
      'Use recent requests to measure availability and first token time; probe idle channels at the configured interval.',
      'Randomly check a configured GPT 6.1 Sol, 6.2 Sol, 6.1 Astra or 6.2 Astra model at each interval.',
      'Model identification interval (minutes)',
      'Default: 120 minutes. Checks align to the interval boundary (UTC+8).',
      'Model identification requires a GPT category and a configured GPT 6.1/6.2 Sol or Astra model.',
      'model_detection_interval_minutes must be between 1 and 1440, or 0 for the default',
    ]) {
      expect(
        Object.hasOwn(resource.translation, key),
        `${language}: ${key}`
      ).toBe(true)
      expect(instance.exists(key), `${language}: ${key}`).toBe(true)
      if (language !== 'en') {
        expect(instance.t(key), `${language}: ${key}`).not.toBe(key)
      }
    }
  }
})

test('operational consoles resolve their copy in the active language namespace', async () => {
  const instance = createInstance()
  await instance.init({
    resources,
    fallbackLng: false,
    keySeparator: false,
    nsSeparator: false,
  })
  for (const [language, resource] of Object.entries(resources)) {
    await instance.changeLanguage(language)
    for (const key of [
      'Operations center',
      'Backups',
      'Subsites',
      'Small request retention',
      'Clear retained requests?',
      'View retained request {{id}}',
    ]) {
      expect(instance.exists(key), `${language}: ${key}`).toBe(true)
      expect(
        Object.hasOwn(resource.translation, key),
        `${language}: ${key}`
      ).toBe(true)
    }
    expect(instance.t('View retained request {{id}}', { id: 42 })).toContain(
      '42'
    )
  }
})
