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
import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import {
  StreamTpsCell,
  TimingMetricsCell,
} from '../../components/timing-metrics-cell'
import { getPostFirstTokenRate } from '../throughput'

describe('post-first-token output rate', () => {
  it('uses the generation interval while keeping whole-request TPS distinct', () => {
    expect(getPostFirstTokenRate(100, 200, 2)).toBeCloseTo(55.5556)
    render(
      <>
        <StreamTpsCell isStream tokensPerSecond={50} />
        <TimingMetricsCell
          isStream
          completionTokens={100}
          frtMs={200}
          useTimeSec={2}
        />
      </>
    )
    expect(screen.getByText('50 t/s')).toBeTruthy()
    expect(screen.getByText('55.6 t/s')).toBeTruthy()
    expect(screen.getByText('After first token')).toBeTruthy()
  })

  it.each([
    [100, undefined, 2],
    [100, null, 2],
    [19, 0, 2],
    [100, 6900, 7.39],
    [100, 2710, 2.714],
    [100, 200, 1],
    [100, -1, 2],
    [100, Infinity, 2],
    [Infinity, 0, 2],
    [100, 0, Number.NaN],
    [100, 0, 0],
    [100, 3000, 2],
    [100, 60_001, 60.6],
  ])(
    'hides unreliable samples: %s tokens / %s ms first / %s seconds total',
    (tokens, first, duration) => {
      expect(getPostFirstTokenRate(tokens, first, duration)).toBeNull()
    }
  )

  it('accepts a real zero-ms first token and keeps nonstream rows unchanged', () => {
    expect(getPostFirstTokenRate(20, 0, 1)).toBe(20)
    render(
      <TimingMetricsCell
        isStream={false}
        completionTokens={100}
        frtMs={200}
        useTimeSec={2}
      />
    )
    expect(screen.queryByText('After first token')).toBeNull()
  })
})
