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
import { act, render, screen } from '@testing-library/react'
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { afterEach, expect, test, vi } from 'vitest'

import en from '@/i18n/locales/en.json'
import fr from '@/i18n/locales/fr.json'
import ja from '@/i18n/locales/ja.json'
import ru from '@/i18n/locales/ru.json'
import viLocale from '@/i18n/locales/vi.json'
import zhTW from '@/i18n/locales/zh-TW.json'
import zh from '@/i18n/locales/zh.json'
import { getFreeFastWindow } from '@/lib/free-fast'

import { FastBadge, GroupFreeFastBadge } from '../fast-badge'

afterEach(() => vi.useRealTimers())

test.each([
  ['2026-12-09T05:59:59.999Z', false],
  ['2026-12-09T06:00:00Z', true],
  ['2026-12-09T08:59:59.999Z', true],
  ['2026-12-09T09:00:00Z', false],
])('uses the configured Beijing daily window at %s', (date, expected) => {
  expect(
    getFreeFastWindow({ free_fast_enabled: true }, Date.parse(date))?.active
  ).toBe(expected)
})

test.each([
  ['2026-12-09T14:00:00Z', true],
  ['2026-12-09T17:59:59Z', true],
  ['2026-12-09T18:00:00Z', false],
  ['2026-12-09T12:00:00Z', false],
])('supports a custom schedule across midnight at %s', (date, expected) => {
  expect(
    getFreeFastWindow(
      {
        free_fast_enabled: true,
        free_fast_start_time: '22:00',
        free_fast_end_time: '02:00',
      },
      Date.parse(date)
    )?.active
  ).toBe(expected)
})

test.each([
  {},
  { free_fast_enabled: false },
  { free_fast_enabled: true, free_fast_start_time: '25:00' },
  { free_fast_enabled: true, free_fast_start_time: '17:00' },
])('does not show a notice for an absent or invalid policy: %o', (schedule) => {
  const view = render(<GroupFreeFastBadge {...schedule} />)
  expect(view.container).toBeEmptyDOMElement()
})

test('updates at both schedule boundaries without reloading', () => {
  vi.useFakeTimers()
  vi.setSystemTime(new Date('2026-12-09T05:59:59Z'))
  render(<GroupFreeFastBadge free_fast_enabled />)
  expect(screen.getByText('Peak-time free Fast (outside hours)')).toHaveClass(
    'text-muted-foreground'
  )
  act(() => vi.advanceTimersByTime(1000))
  expect(screen.getByText('Free Fast')).toHaveClass('text-primary')
  act(() => vi.advanceTimersByTime(3 * 60 * 60 * 1000))
  expect(screen.getByText('Peak-time free Fast (outside hours)')).toHaveClass(
    'text-muted-foreground'
  )
})

test('resyncs a suspended page and supports schedule updates', () => {
  vi.useFakeTimers()
  vi.setSystemTime(new Date('2026-12-09T06:30:00Z'))
  const view = render(<GroupFreeFastBadge free_fast_enabled />)
  expect(screen.getByText('Free Fast')).toBeVisible()
  vi.setSystemTime(new Date('2026-12-09T10:00:00Z'))
  act(() => document.dispatchEvent(new Event('visibilitychange')))
  expect(screen.getByText('Peak-time free Fast (outside hours)')).toBeVisible()
  view.rerender(
    <GroupFreeFastBadge
      free_fast_enabled
      free_fast_start_time='18:00'
      free_fast_end_time='19:00'
    />
  )
  expect(screen.getByText('Free Fast')).toHaveAttribute(
    'title',
    'Free Fast daily: 18:00–19:00 (UTC+8)'
  )
  view.rerender(<GroupFreeFastBadge free_fast_enabled={false} />)
  expect(view.container).toBeEmptyDOMElement()
})

test('responds to language changes with complete seven-language free labels', async () => {
  vi.useFakeTimers()
  vi.setSystemTime(new Date('2026-12-09T06:30:00Z'))
  const i18n = createInstance()
  await i18n.use(initReactI18next).init({
    lng: 'en',
    fallbackLng: 'en',
    resources: { en, zh, 'zh-TW': zhTW, fr, ja, ru, vi: viLocale },
  })
  render(
    <I18nextProvider i18n={i18n}>
      <GroupFreeFastBadge free_fast_enabled />
      <FastBadge free />
    </I18nextProvider>
  )
  for (const locale of ['en', 'zh', 'zh-TW', 'fr', 'ja', 'ru', 'vi']) {
    await act(() => i18n.changeLanguage(locale))
    expect(screen.getByText(i18n.t('Free Fast'))).toBeVisible()
    expect(screen.getByText(i18n.t('Fast · Free'))).toBeVisible()
  }
})
