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
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { useChannelKeyDisclosure } from '../use-channel-key-disclosure'

const verification = vi.hoisted(() => ({
  cancel: vi.fn(),
  requestVerification: vi.fn(async () => ({ proof_token: 'fixture-proof' })),
}))
vi.mock('@/features/auth/secure-verification', () => ({
  useSecureVerification: () => verification,
}))

beforeEach(() => {
  vi.useFakeTimers()
  vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, data: { key: 'fixture-only-key' } },
  })
})
afterEach(() => {
  cleanup()
  vi.useRealTimers()
  vi.restoreAllMocks()
  vi.clearAllMocks()
})

test('a disclosed channel key is concealed after 60 seconds and focusing does not extend it', async () => {
  const hook = renderHook(() => useChannelKeyDisclosure(true, 123))
  await act(async () => {
    await hook.result.current.handleRevealKey()
  })
  expect(hook.result.current.channelKey).toBe('fixture-only-key')
  act(() => {
    vi.advanceTimersByTime(59_000)
    window.dispatchEvent(new Event('focus'))
  })
  expect(hook.result.current.channelKey).toBe('fixture-only-key')
  act(() => {
    vi.advanceTimersByTime(1_000)
  })
  expect(hook.result.current.channelKey).toBeNull()
  expect(api.post).toHaveBeenCalledTimes(1)
})

test.each(['close', 'switch'] as const)(
  'closing or switching clears the disclosed key and its timer: %s',
  async (change) => {
    const hook = renderHook(
      ({ open, id }) => useChannelKeyDisclosure(open, id),
      { initialProps: { open: true, id: 123 } }
    )
    await act(async () => {
      await hook.result.current.handleRevealKey()
    })
    expect(vi.getTimerCount()).toBe(1)
    hook.rerender({
      open: change !== 'close',
      id: change === 'switch' ? 456 : 123,
    })
    expect(hook.result.current.channelKey).toBeNull()
    expect(vi.getTimerCount()).toBe(0)
  }
)

test('backgrounding conceals the key and cancels a pending key fetch before it can publish', async () => {
  const hook = renderHook(() => useChannelKeyDisclosure(true, 123))
  await act(async () => {
    await hook.result.current.handleRevealKey()
  })
  vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden')
  act(() => {
    document.dispatchEvent(new Event('visibilitychange'))
  })
  expect(hook.result.current.channelKey).toBeNull()
  expect(vi.getTimerCount()).toBe(0)
  vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
  let resolve!: (value: unknown) => void
  const post = vi.mocked(api.post).mockImplementationOnce(
    () =>
      new Promise((finish) => {
        resolve = finish
      })
  )
  let pending!: Promise<void>
  await act(async () => {
    pending = hook.result.current.handleRevealKey()
    await Promise.resolve()
  })
  const signal = post.mock.calls.at(-1)?.[2]?.signal
  vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden')
  act(() => {
    document.dispatchEvent(new Event('visibilitychange'))
  })
  expect(signal?.aborted).toBe(true)
  await act(async () => {
    resolve({ data: { success: true, data: { key: 'late-fixture-key' } } })
    await pending
  })
  expect(hook.result.current.channelKey).toBeNull()
  expect(hook.result.current.isChannelKeyLoading).toBe(false)
})

test('unmount releases the conceal timer', async () => {
  const hook = renderHook(() => useChannelKeyDisclosure(true, 123))
  await act(async () => {
    await hook.result.current.handleRevealKey()
  })
  hook.unmount()
  expect(vi.getTimerCount()).toBe(0)
})
