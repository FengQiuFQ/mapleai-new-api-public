import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { channelSchema } from '../../types'
import { CopyChannelDialog } from '../dialogs/copy-channel-dialog'

vi.mock('../channels-provider', () => ({
  useChannels: () => ({
    currentRow: channelSchema.parse({
      id: 9,
      type: 1,
      key: '',
      name: 'Fixture channel',
      status: 1,
      created_time: 0,
      test_time: 0,
      response_time: 0,
      balance_updated_time: 0,
      models: 'fixture-model',
    }),
  }),
}))

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

test('retrying a lost copy response preserves operation identity and changing its fields creates a new operation', async () => {
  const post = vi
    .spyOn(api, 'post')
    .mockRejectedValue(new Error('Network response lost'))
  const close = vi.fn()
  const query = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={query}>
      <CopyChannelDialog open onOpenChange={close} />
    </QueryClientProvider>
  )
  const user = userEvent.setup()
  const copy = screen.getByRole('button', { name: 'Copy Channel' })
  await user.click(copy)
  await waitFor(() => expect(copy).toBeEnabled())
  await user.click(copy)
  await waitFor(() => expect(post).toHaveBeenCalledTimes(2))
  const first = post.mock.calls[0][2]
  const retry = post.mock.calls[1][2]
  expect(first?.headers?.['Idempotency-Key']).toBeTruthy()
  expect(retry?.headers?.['Idempotency-Key']).toBe(
    first?.headers?.['Idempotency-Key']
  )
  expect(first?.params).toEqual({ suffix: '_copy', reset_balance: true })
  expect(close).not.toHaveBeenCalled()
  await user.clear(screen.getByLabelText('Name Suffix'))
  await user.type(screen.getByLabelText('Name Suffix'), '_edited')
  await user.click(copy)
  await waitFor(() => expect(post).toHaveBeenCalledTimes(3))
  expect(post.mock.calls[2][2]?.headers?.['Idempotency-Key']).not.toBe(
    first?.headers?.['Idempotency-Key']
  )
  expect(post.mock.calls[2][2]?.params).toEqual({
    suffix: '_edited',
    reset_balance: true,
  })
})
