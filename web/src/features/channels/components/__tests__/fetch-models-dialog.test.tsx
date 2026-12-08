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
import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { channelSchema, type Channel } from '../../types'
import { FetchModelsDialog } from '../dialogs/fetch-models-dialog'

const current = vi.hoisted(() => ({ channel: null as Channel | null }))
vi.mock('../channels-provider', () => ({
  useChannels: () => ({ currentRow: current.channel }),
}))

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  current.channel = null
})

function channel(id: number) {
  return channelSchema.parse({
    id,
    type: 1,
    key: '',
    name: `Channel ${id}`,
    status: 1,
    created_time: 0,
    test_time: 0,
    response_time: 0,
    balance_updated_time: 0,
    models: `gpt-${id}`,
  })
}

function client() {
  return new QueryClient({ defaultOptions: { queries: { retry: false } } })
}

test('switching a channel discards the old fetch even when the transport resolves after cancellation', async () => {
  let complete!: (value: unknown) => void
  let oldSignal: AbortSignal | undefined
  vi.spyOn(api, 'get')
    .mockImplementationOnce((_url, config) => {
      oldSignal = config?.signal as AbortSignal
      return new Promise((resolve) => {
        complete = resolve
      })
    })
    .mockResolvedValue({ data: { success: true, data: ['gpt-2'] } })
  const query = client()
  const close = vi.fn()
  current.channel = channel(1)
  const view = render(
    <QueryClientProvider client={query}>
      <FetchModelsDialog open onOpenChange={close} />
    </QueryClientProvider>
  )
  await waitFor(() => expect(api.get).toHaveBeenCalledTimes(1))
  current.channel = channel(2)
  view.rerender(
    <QueryClientProvider client={query}>
      <FetchModelsDialog open onOpenChange={close} />
    </QueryClientProvider>
  )
  expect(await screen.findByRole('checkbox', { name: 'gpt-2' })).toBeChecked()
  expect(oldSignal?.aborted).toBe(true)
  await act(async () => {
    complete({ data: { success: true, data: ['gpt-1-old'] } })
  })
  expect(
    screen.queryByRole('checkbox', { name: 'gpt-1-old' })
  ).not.toBeInTheDocument()
  expect(screen.getByRole('checkbox', { name: 'gpt-2' })).toBeChecked()
})

test('closing and reopening the same channel starts a new discovery session', async () => {
  let complete!: (value: unknown) => void
  vi.spyOn(api, 'get')
    .mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          complete = resolve
        })
    )
    .mockResolvedValue({ data: { success: true, data: ['gpt-reopened'] } })
  const query = client()
  const close = vi.fn()
  current.channel = channel(1)
  const view = render(
    <QueryClientProvider client={query}>
      <FetchModelsDialog open onOpenChange={close} />
    </QueryClientProvider>
  )
  await waitFor(() => expect(api.get).toHaveBeenCalledTimes(1))
  view.rerender(
    <QueryClientProvider client={query}>
      <FetchModelsDialog open={false} onOpenChange={close} />
    </QueryClientProvider>
  )
  view.rerender(
    <QueryClientProvider client={query}>
      <FetchModelsDialog open onOpenChange={close} />
    </QueryClientProvider>
  )
  expect(
    await screen.findByRole('checkbox', { name: 'gpt-reopened' })
  ).toBeVisible()
  await act(async () => {
    complete({ data: { success: true, data: ['gpt-first-session'] } })
  })
  expect(
    screen.queryByRole('checkbox', { name: 'gpt-first-session' })
  ).not.toBeInTheDocument()
})

test('a late save refreshes the list without closing another channel dialog or saving its models', async () => {
  const user = userEvent.setup()
  let complete!: (value: unknown) => void
  vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data: [String(url).endsWith('/1') ? 'gpt-1' : 'gpt-2'],
    },
  }))
  const put = vi.spyOn(api, 'put').mockImplementationOnce(
    () =>
      new Promise((resolve) => {
        complete = resolve
      })
  )
  const query = client()
  const invalidate = vi.spyOn(query, 'invalidateQueries')
  const close = vi.fn()
  current.channel = channel(1)
  const view = render(
    <QueryClientProvider client={query}>
      <FetchModelsDialog open onOpenChange={close} />
    </QueryClientProvider>
  )
  await screen.findByRole('checkbox', { name: 'gpt-1' })
  await user.click(screen.getByRole('button', { name: 'Save Models' }))
  expect(put).toHaveBeenCalledWith(
    '/api/channel/',
    { id: 1, models: 'gpt-1' },
    expect.anything()
  )
  current.channel = channel(2)
  view.rerender(
    <QueryClientProvider client={query}>
      <FetchModelsDialog open onOpenChange={close} />
    </QueryClientProvider>
  )
  await screen.findByRole('checkbox', { name: 'gpt-2' })
  await act(async () => {
    complete({ data: { success: true } })
  })
  expect(invalidate).toHaveBeenCalled()
  expect(close).not.toHaveBeenCalled()
  expect(screen.getByRole('button', { name: 'Save Models' })).toBeEnabled()
  expect(put).toHaveBeenCalledTimes(1)
})

test('a failed model fetch retains a usable retry without enabling save', async () => {
  const user = userEvent.setup()
  vi.spyOn(api, 'get')
    .mockResolvedValueOnce({
      data: {
        success: false,
        message: 'Model list is temporarily unavailable',
      },
    })
    .mockResolvedValue({ data: { success: true, data: ['gpt-1'] } })
  current.channel = channel(1)
  render(
    <QueryClientProvider client={client()}>
      <FetchModelsDialog open onOpenChange={vi.fn()} />
    </QueryClientProvider>
  )
  expect(
    await screen.findByText('Model list is temporarily unavailable')
  ).toBeVisible()
  expect(
    screen.queryByRole('button', { name: 'Save Models' })
  ).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Retry' }))
  expect(await screen.findByRole('checkbox', { name: 'gpt-1' })).toBeChecked()
  expect(screen.getByRole('button', { name: 'Save Models' })).toBeEnabled()
})
