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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  flexRender,
  getCoreRowModel,
  useReactTable,
} from '@tanstack/react-table'
import { act, render, screen, within } from '@testing-library/react'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { describe, expect, it } from 'vitest'

import { toIntlLocale } from '@/i18n/languages'
import en from '@/i18n/locales/en.json'
import fr from '@/i18n/locales/fr.json'
import ja from '@/i18n/locales/ja.json'
import ru from '@/i18n/locales/ru.json'
import vi from '@/i18n/locales/vi.json'
import zhTW from '@/i18n/locales/zh-TW.json'
import zh from '@/i18n/locales/zh.json'

import { usageLogSchema } from '../../data/schema'
import {
  formatTimingDuration,
  getFirstResponseTimeColor,
  getResponseTimeColor,
} from '../../lib/format'
import { useCommonLogsColumns } from '../columns/common-logs-columns'
import { DetailsDialog } from '../dialogs/details-dialog'
import { TimingMetricsCell } from '../timing-metrics-cell'
import { UsageLogsProvider } from '../usage-logs-provider'

const preciseLog = usageLogSchema.parse({
  id: 1,
  user_id: 1,
  created_at: 1,
  type: 2,
  content: '',
  completion_tokens: 9,
  is_stream: true,
  use_time: 2,
  other: JSON.stringify({ frt: 1900, duration_ms: 2050 }),
})

function DesktopTiming() {
  const table = useReactTable({
    data: [preciseLog],
    columns: useCommonLogsColumns(false, false),
    getCoreRowModel: getCoreRowModel(),
  })
  return table
    .getRowModel()
    .rows[0].getAllCells()
    .filter((cell) => ['is_stream', 'use_time'].includes(cell.column.id))
    .map((cell) => (
      <div key={cell.column.id}>
        {flexRender(cell.column.columnDef.cell, cell.getContext())}
      </div>
    ))
}

function renderTimingView(view: 'desktop' | 'details') {
  return render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <UsageLogsProvider>
        {view === 'desktop' ? (
          <DesktopTiming />
        ) : (
          <DetailsDialog
            log={preciseLog}
            isAdmin={false}
            isRoot={false}
            open
            onOpenChange={() => undefined}
          />
        )}
      </UsageLogsProvider>
    </QueryClientProvider>
  )
}

describe('usage timing display', () => {
  it('uses the same generation speed in the desktop stream and timing columns', () => {
    renderTimingView('desktop')
    expect(screen.getAllByText('60 t/s')).toHaveLength(2)
    expect(screen.getByText('2.05s')).toBeVisible()
    expect(screen.queryByText('5 t/s')).not.toBeInTheDocument()
  })

  it('keeps detail timing consistent with desktop and mobile summaries', () => {
    renderTimingView('details')
    const dialog = screen.getByRole('dialog')
    expect(within(dialog).getByText('1.90s')).toBeVisible()
    expect(within(dialog).getByText('2.05s')).toBeVisible()
    expect(within(dialog).getByText('60 t/s')).toBeVisible()
    expect(within(dialog).queryByText(/FRT:/)).not.toBeInTheDocument()
  })
  it('aligns desktop timing values and shows precise recorded milliseconds', () => {
    render(
      <TimingMetricsCell
        isStream
        completionTokens={9}
        useTimeSec={2}
        durationMs={2050}
        frtMs={1900}
      />
    )
    expect(screen.getByText('1.90s')).toBeVisible()
    expect(screen.getByText('2.05s')).toBeVisible()
    expect(screen.getByText('60 t/s')).toBeVisible()
    expect(screen.getByText('First token').closest('.grid')).toHaveClass(
      'grid-cols-[max-content_max-content]'
    )
    expect(screen.getByText('After first token')).not.toHaveAttribute('title')
    expect(document.querySelector('[title*="recorded duration"]')).toBeNull()
  })

  it.each([
    [0, '0ms'],
    [54.25, '54.25ms'],
    [1234, '1.23s'],
    [125678, '2m 6s'],
    [3678123, '1h 1m'],
  ])('formats a %s millisecond interval as %s', (milliseconds, expected) => {
    expect(formatTimingDuration(milliseconds)).toBe(expected)
  })

  it('treats a recorded zero-ms first token as valid timing', () => {
    render(
      <TimingMetricsCell
        isStream
        completionTokens={1}
        useTimeSec={1}
        frtMs={0}
      />
    )
    expect(screen.getByText('0ms')).toHaveClass('text-(--service-healthy)')
    expect(screen.getByText('1.00s')).toHaveClass('text-(--service-healthy)')
  })

  it('uses latency thresholds rather than output volume for timing state', () => {
    expect(getFirstResponseTimeColor(9)).toBe('success')
    expect(getFirstResponseTimeColor(10)).toBe('warning')
    expect(getFirstResponseTimeColor(30)).toBe('danger')
    expect(getResponseTimeColor(59)).toBe('success')
    expect(getResponseTimeColor(60)).toBe('warning')
    expect(getResponseTimeColor(180)).toBe('danger')
    render(
      <TimingMetricsCell
        isStream
        completionTokens={1}
        useTimeSec={180}
        frtMs={10000}
      />
    )
    expect(screen.getByText('10.00s')).toHaveClass('text-(--service-unstable)')
    expect(screen.getByText('3m 0s')).toHaveClass('text-destructive')
  })
})

const languages = { en, fr, ja, ru, vi, zhCN: zh, zhTW }

describe('localized timing', () => {
  it.each(Object.entries(languages))(
    'translates generation timing and formats %s numbers',
    async (language, resource) => {
      const instance = createInstance()
      await instance.init({
        lng: language,
        fallbackLng: 'en',
        resources: { [language]: resource, en },
      })
      render(
        <I18nextProvider i18n={instance}>
          <TimingMetricsCell
            isStream
            completionTokens={9}
            useTimeSec={2}
            durationMs={2050}
            frtMs={1900}
          />
        </I18nextProvider>
      )
      const key = 'After first token'
      const translations = resource.translation as Record<string, string>
      expect(translations[key]).toBeTruthy()
      expect(screen.getByText(translations[key])).toBeVisible()
      const expectedNumber = new Intl.NumberFormat(toIntlLocale(language), {
        minimumFractionDigits: 2,
        maximumFractionDigits: 2,
      }).format(2.05)
      expect(screen.getByText(`${expectedNumber}s`)).toBeVisible()
    }
  )

  it('updates precise timing when the interface language changes', async () => {
    const instance = createInstance()
    await instance.init({ lng: 'en', fallbackLng: 'en', resources: { en, fr } })
    render(
      <I18nextProvider i18n={instance}>
        <TimingMetricsCell
          isStream
          completionTokens={9}
          useTimeSec={2}
          durationMs={2050}
          frtMs={1900}
        />
      </I18nextProvider>
    )
    expect(screen.getByText('2.05s')).toBeVisible()
    await act(() => instance.changeLanguage('fr'))
    expect(screen.getByText('2,05s')).toBeVisible()
    expect(screen.getByText('Après le premier token')).toBeVisible()
  })

  it('falls back to the runtime number locale for an invalid interface language', () => {
    expect(formatTimingDuration(2050, toIntlLocale('not_a_language'))).toBe(
      '2.05s'
    )
  })
})
