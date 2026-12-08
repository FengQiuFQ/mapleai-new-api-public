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
import { afterEach, describe, expect, it, vi } from 'vitest'

import { transitionTheme } from '../theme-transition'

afterEach(() => {
  vi.unstubAllGlobals()
  Reflect.deleteProperty(document, 'startViewTransition')
})

describe('theme frame transition', () => {
  it('applies immediately when the browser does not support transitions', () => {
    const update = vi.fn()
    transitionTheme(update)
    expect(update).toHaveBeenCalledOnce()
  })

  it('skips motion completely for reduced-motion users', () => {
    const start = vi.fn()
    Object.defineProperty(document, 'startViewTransition', {
      configurable: true,
      value: start,
    })
    const update = vi.fn()
    transitionTheme(update)
    expect(update).toHaveBeenCalledOnce()
    expect(start).not.toHaveBeenCalled()
  })

  it('lets a newer theme choice replace an in-progress transition', () => {
    vi.stubGlobal('matchMedia', () => ({ matches: false }))
    const firstSkip = vi.fn()
    const secondSkip = vi.fn()
    const start = vi
      .fn()
      .mockImplementationOnce((update: () => void) => {
        update()
        return {
          skipTransition: firstSkip,
          ready: Promise.resolve(),
          finished: new Promise(() => {}),
        }
      })
      .mockImplementationOnce((update: () => void) => {
        update()
        return {
          skipTransition: secondSkip,
          ready: Promise.resolve(),
          finished: Promise.resolve(),
        }
      })
    Object.defineProperty(document, 'startViewTransition', {
      configurable: true,
      value: start,
    })
    const first = vi.fn()
    const second = vi.fn()
    transitionTheme(first)
    transitionTheme(second)
    expect(firstSkip).toHaveBeenCalledOnce()
    expect(first).toHaveBeenCalledOnce()
    expect(second).toHaveBeenCalledOnce()
  })

  it('keeps the latest choice when an older snapshot callback arrives late or aborts', async () => {
    vi.stubGlobal('matchMedia', () => ({ matches: false }))
    const callbacks: (() => void)[] = []
    Object.defineProperty(document, 'startViewTransition', {
      configurable: true,
      value: (update: () => void) => {
        callbacks.push(update)
        return {
          skipTransition: vi.fn(),
          ready: Promise.reject(
            new DOMException('Viewport changed', 'AbortError')
          ),
          finished: Promise.resolve(),
        }
      },
    })
    const oldChoice = vi.fn()
    const newChoice = vi.fn()
    transitionTheme(oldChoice)
    transitionTheme(newChoice)
    callbacks[1]()
    callbacks[0]()
    await Promise.resolve()
    expect(newChoice).toHaveBeenCalledOnce()
    expect(oldChoice).not.toHaveBeenCalled()
  })
})
