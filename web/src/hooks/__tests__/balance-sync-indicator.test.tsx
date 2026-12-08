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
import { act, cleanup, renderHook } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import {
  BALANCE_FLASH_CYCLE_MS,
  useBalanceSyncIndicator,
  type BalanceSyncState,
} from '../use-balance-sync-indicator'

beforeEach(() => {
  vi.useFakeTimers()
  vi.setSystemTime(new Date('2026-12-07T00:00:00Z'))
})

afterEach(() => {
  cleanup()
  vi.clearAllTimers()
  vi.useRealTimers()
})

function indicator(initial: BalanceSyncState) {
  return renderHook((source) => useBalanceSyncIndicator(source), {
    initialProps: initial,
  })
}

describe('balance synchronization indicator', () => {
  it.each(['fresh', 'failed', 'loading'] as const)(
    'initial %s truth is displayed immediately',
    (source) => {
      expect(indicator(source).result.current).toBe(source)
    }
  )

  it('a new refresh starts the loading indicator immediately', () => {
    const hook = indicator('fresh')
    hook.rerender('loading')
    expect(hook.result.current).toBe('loading')
  })

  it('a fast successful refresh stays busy until one complete flash ends', () => {
    const hook = indicator('loading')
    act(() => vi.advanceTimersByTime(80))
    hook.rerender('fresh')
    act(() => vi.advanceTimersByTime(BALANCE_FLASH_CYCLE_MS - 81))
    expect(hook.result.current).toBe('loading')
    act(() => vi.advanceTimersByTime(1))
    expect(hook.result.current).toBe('fresh')
  })

  it('a refresh completed in the same instant still shows one complete flash', () => {
    const hook = indicator('loading')
    hook.rerender('fresh')
    expect(hook.result.current).toBe('loading')
    act(() => vi.advanceTimersByTime(BALANCE_FLASH_CYCLE_MS))
    expect(hook.result.current).toBe('fresh')
  })

  it('a longer refresh settles at the end of its current flash cycle', () => {
    const hook = indicator('loading')
    act(() => vi.advanceTimersByTime(1100))
    hook.rerender('fresh')
    act(() => vi.advanceTimersByTime(299))
    expect(hook.result.current).toBe('loading')
    act(() => vi.advanceTimersByTime(1))
    expect(hook.result.current).toBe('fresh')
  })

  it('completion exactly on the cycle boundary settles immediately', () => {
    const hook = indicator('loading')
    act(() => vi.advanceTimersByTime(BALANCE_FLASH_CYCLE_MS))
    hook.rerender('fresh')
    expect(hook.result.current).toBe('fresh')
  })

  it('a failed refresh ends the busy indicator with failed truth', () => {
    const hook = indicator('loading')
    act(() => vi.advanceTimersByTime(80))
    hook.rerender('failed')
    act(() => vi.advanceTimersByTime(620))
    expect(hook.result.current).toBe('failed')
  })

  it('the latest failure replaces an earlier pending fresh result', () => {
    const hook = indicator('loading')
    act(() => vi.advanceTimersByTime(80))
    hook.rerender('fresh')
    act(() => vi.advanceTimersByTime(120))
    hook.rerender('failed')
    act(() => vi.advanceTimersByTime(500))
    expect(hook.result.current).toBe('failed')
  })

  it('a new request during a held flash keeps the original cycle clock', () => {
    const hook = indicator('loading')
    act(() => vi.advanceTimersByTime(80))
    hook.rerender('fresh')
    act(() => vi.advanceTimersByTime(120))
    hook.rerender('loading')
    act(() => vi.advanceTimersByTime(100))
    hook.rerender('fresh')
    act(() => vi.advanceTimersByTime(400))
    expect(hook.result.current).toBe('fresh')
  })

  it('a later request after settling starts its own complete flash', () => {
    const hook = indicator('loading')
    hook.rerender('fresh')
    act(() => vi.advanceTimersByTime(700))
    act(() => vi.advanceTimersByTime(100))
    hook.rerender('loading')
    act(() => vi.advanceTimersByTime(80))
    hook.rerender('fresh')
    act(() => vi.advanceTimersByTime(619))
    expect(hook.result.current).toBe('loading')
    act(() => vi.advanceTimersByTime(1))
    expect(hook.result.current).toBe('fresh')
  })

  it('unmounting releases a pending flash completion timer', () => {
    const hook = indicator('loading')
    hook.rerender('fresh')
    hook.unmount()
    expect(vi.getTimerCount()).toBe(0)
  })
})
