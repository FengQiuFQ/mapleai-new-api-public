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
import { render, screen, within, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'

import { StatusStrip } from '../components/status-strip'
import type { ServiceStatusBucket } from '../types'

const start = new Date(2026, 8, 14, 11, 10).getTime() / 1000
const step = 300

const buckets: ServiceStatusBucket[] = [
  {
    start,
    request_count: 0,
    success_count: 0,
    avg_latency_ms: null,
    avg_ttft_ms: null,
  },
  {
    start: start + step,
    request_count: 20,
    success_count: 20,
    avg_latency_ms: 1200,
    avg_ttft_ms: 300,
    p50_ttft_ms: 300,
    latency_sample_count: 20,
    ttft_sample_count: 20,
  },
  {
    start: start + 2 * step,
    request_count: 5,
    success_count: 1,
    avg_latency_ms: 900,
    avg_ttft_ms: null,
  },
]

function renderStrip() {
  render(
    <StatusStrip
      group='primary'
      buckets={buckets}
      stepSeconds={step}
      windowEnd={start + 2 * step + 120}
    />
  )
  const strip = screen.getByRole('list', {
    name: 'Status history of primary, oldest first',
  })
  return within(strip).getAllByRole('listitem')
}

describe('StatusStrip', () => {
  it('names measured periods with their time, health, availability and first token only', () => {
    const segments = renderStrip()

    expect(segments).toHaveLength(3)
    expect(segments[0]).toHaveAccessibleName(
      '09-14 11:10 – 11:15, No data, Availability —, First token —'
    )
    expect(segments[1]).toHaveAccessibleName(
      '09-14 11:15 – 11:20, Healthy, Availability 100%, First token 300ms'
    )
  })

  it('ends the period in progress at the window end', () => {
    const segments = renderStrip()

    expect(segments[2]).toHaveAccessibleName(
      '09-14 11:20 – 11:22, Unstable, Availability 20%, First token —'
    )
  })

  it('exposes only the newest period as the tab stop', async () => {
    const user = userEvent.setup()
    const segments = renderStrip()

    expect(segments.map((segment) => segment.tabIndex)).toEqual([-1, -1, 0])
    await user.tab()
    expect(segments[2]).toHaveFocus()
  })

  it('moves focus between periods with arrow, Home and End keys', async () => {
    const user = userEvent.setup()
    const segments = renderStrip()
    await user.tab()

    await user.keyboard('{ArrowLeft}')
    expect(segments[1]).toHaveFocus()
    await user.keyboard('{Home}')
    expect(segments[0]).toHaveFocus()
    await user.keyboard('{ArrowLeft}')
    expect(segments[0]).toHaveFocus()
    await user.keyboard('{End}')
    expect(segments[2]).toHaveFocus()
    await user.keyboard('{ArrowRight}')
    expect(segments[2]).toHaveFocus()
  })

  it('makes the last focused period the tab stop of the strip', async () => {
    const user = userEvent.setup()
    const segments = renderStrip()
    await user.tab()
    await user.keyboard('{Home}')

    expect(segments.map((segment) => segment.tabIndex)).toEqual([0, -1, -1])
  })

  it('pins a period on tap and dismisses it with Escape', async () => {
    const user = userEvent.setup()
    const segments = renderStrip()
    await user.click(segments[1])
    const tooltip = await screen.findByRole('tooltip')
    expect(tooltip).toHaveTextContent('Availability 100%')
    expect(tooltip).toHaveTextContent('First token 300ms')
    expect(tooltip).not.toHaveTextContent(
      /requests|latency samples|first-token samples/i
    )
    await user.keyboard('{Escape}')
    await waitFor(() =>
      expect(screen.queryByRole('tooltip')).not.toBeInTheDocument()
    )
  })
})
