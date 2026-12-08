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
import { afterEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import {
  useChannelModelDiscovery,
  type ChannelModelDiscoveryRequest,
} from '../use-channel-model-discovery'

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

test('switching requests aborts the old operation and a late result cannot replace the current models', async () => {
  let finishOld!: (models: string[]) => void
  const oldResult = new Promise<string[]>((resolve) => {
    finishOld = resolve
  })
  let oldSignal!: AbortSignal
  const first: ChannelModelDiscoveryRequest = {
    kind: 'custom',
    fetcher: async (signal) => {
      oldSignal = signal
      return oldResult
    },
  }
  const second: ChannelModelDiscoveryRequest = {
    kind: 'custom',
    fetcher: async () => ['new-model'],
  }
  const hook = renderHook(
    ({ request }) => useChannelModelDiscovery({ enabled: true, request }),
    { initialProps: { request: first } }
  )
  let pending!: Promise<string[] | undefined>
  act(() => {
    pending = hook.result.current.fetch()
  })
  hook.rerender({ request: second })
  expect(oldSignal.aborted).toBe(true)
  await act(async () => {
    await hook.result.current.fetch()
  })
  expect(hook.result.current.models).toEqual(['new-model'])
  await act(async () => {
    finishOld(['old-model'])
    await pending
  })
  expect(hook.result.current.models).toEqual(['new-model'])
})

test('disabling discovery aborts the request and hides previous models', async () => {
  let signal!: AbortSignal
  const request: ChannelModelDiscoveryRequest = {
    kind: 'custom',
    fetcher: async (value) => {
      signal = value
      return new Promise(() => {})
    },
  }
  const hook = renderHook(
    ({ enabled }) => useChannelModelDiscovery({ enabled, request }),
    { initialProps: { enabled: true } }
  )
  act(() => {
    void hook.result.current.fetch()
  })
  hook.rerender({ enabled: false })
  expect(signal.aborted).toBe(true)
  expect(hook.result.current.models).toEqual([])
  expect(hook.result.current.status).toBe('idle')
})

test('preview discovery sends current connection fields and cancellation signal through the API boundary', async () => {
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true, data: ['preview-model'] } })
  const data = {
    channel_id: 7,
    type: 1,
    key: 'new-key',
    base_url: 'https://upstream.example',
    header_override: '{"X-Preview":"yes"}',
    proxy: 'socks5://127.0.0.1:1080',
  }
  const request: ChannelModelDiscoveryRequest = { kind: 'preview', data }
  const hook = renderHook(() =>
    useChannelModelDiscovery({ enabled: true, request })
  )
  await act(async () => {
    await hook.result.current.fetch()
  })
  expect(post).toHaveBeenCalledWith(
    '/api/channel/fetch_models',
    data,
    expect.objectContaining({ signal: expect.any(AbortSignal) })
  )
  expect(hook.result.current.models).toEqual(['preview-model'])
})

test('an upstream business failure stays an error instead of becoming an empty successful list', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: false, message: 'preview denied' },
  })
  const request: ChannelModelDiscoveryRequest = { kind: 'saved', channelId: 8 }
  const hook = renderHook(() =>
    useChannelModelDiscovery({ enabled: true, request })
  )
  await act(async () => {
    await hook.result.current.fetch()
  })
  expect(hook.result.current.status).toBe('error')
  expect(hook.result.current.models).toEqual([])
})
