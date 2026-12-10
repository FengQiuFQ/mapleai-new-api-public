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
import { describe, expect, it } from 'vitest'

import en from '@/i18n/locales/en.json'
import fr from '@/i18n/locales/fr.json'
import ja from '@/i18n/locales/ja.json'
import ru from '@/i18n/locales/ru.json'
import vi from '@/i18n/locales/vi.json'
import zhTW from '@/i18n/locales/zh-TW.json'
import zh from '@/i18n/locales/zh.json'

describe('monitoring translations', () => {
  it.each(Object.entries({ en, zh, 'zh-TW': zhTW, fr, ru, ja, vi }))(
    '%s resolves identification and administrator labels through the actual translation namespace',
    async (language, resource) => {
      const instance = createInstance()
      await instance.init({
        lng: language,
        resources: { [language]: resource },
      })
      for (const key of [
        'Unstable',
        'Model identification',
        'Model unconfirmed',
        'Tested model',
        'Identified model',
        'Numeric fingerprint',
        'Active service monitoring',
        'Active checks every {{seconds}} seconds',
        'Updated {{time}} · refreshes every {{seconds}} seconds',
        'Check every channel using its test model at the configured interval. Results update service status and automatic group visibility.',
        'Interval must be between 1 and 1440 minutes',
        'The chain updates automatically when channels change. Configured groups keep their priority; other usable groups are appended.',
        'Model identification every two hours',
        'Rotate the configured GPT text models every two hours on the hour (UTC+8). Adopt results above 60% confidence.',
        'Stop at the first valid sample. Retry empty checks up to three times and mismatches up to twice; prefer a matching result.',
        'No completed model identification results yet',
        'Public channel groups',
        'Internal channel name',
        'Channel monitoring',
        'Official vendor status',
        'Real-time model integrity monitoring',
        'Mismatch',
      ] as const) {
        expect(instance.t(key)).toBe(resource.translation[key])
        if (language !== 'en') expect(instance.t(key)).not.toBe(key)
      }
    }
  )
})
