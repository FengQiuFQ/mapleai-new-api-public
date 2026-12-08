import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { userSubscriptionSchema } from '../../types'
import { SubscriptionAdjustmentDialog } from './subscription-adjustment-dialog'
import { UserSubscriptionsDialog } from './user-subscriptions-dialog'

const subscription = userSubscriptionSchema.parse({
  id: 23,
  user_id: 8,
  plan_id: 3,
  status: 'active',
  start_time: 1,
  end_time: 9999999999,
  amount_total: 1000,
  amount_used: 20,
  daily_limit: 100,
  weekly_limit: 300,
  monthly_limit: 900,
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

it('selects individual windows through the actual user subscription menu and reads back after reset', async () => {
  const user = userEvent.setup()
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data: String(url).endsWith('/plans') ? [] : [{ subscription }],
    },
  }))
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true } })
  render(
    <UserSubscriptionsDialog open onOpenChange={vi.fn()} user={{ id: 8 }} />
  )
  await user.click(await screen.findByRole('button', { name: 'Actions' }))
  await user.click(
    await screen.findByRole('menuitem', {
      name: 'Reset selected quota windows',
    })
  )
  await user.click(screen.getByRole('button', { name: 'Confirm' }))
  expect(await screen.findByRole('alert')).toHaveTextContent(
    'Select at least one quota window'
  )
  expect(post).not.toHaveBeenCalled()
  await user.click(
    screen.getByRole('checkbox', { name: 'Weekly quota window' })
  )
  await user.click(screen.getByRole('button', { name: 'Confirm' }))
  await waitFor(() => expect(post).toHaveBeenCalledOnce())
  expect(post).toHaveBeenCalledWith(
    '/api/subscription/admin/user_subscriptions/23/windows/reset',
    { daily: false, weekly: true, monthly: false },
    { signal: expect.any(AbortSignal) }
  )
  await waitFor(() =>
    expect(
      get.mock.calls.filter(([url]) => String(url).endsWith('/8/subscriptions'))
    ).toHaveLength(2)
  )
})

it('validates whole seconds and submits a single real extension request', async () => {
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true } })
  const changed = vi.fn(async () => {})
  render(
    <SubscriptionAdjustmentDialog
      action={{ type: 'extend', subscription }}
      onClose={vi.fn()}
      onChanged={changed}
    />
  )
  const input = screen.getByLabelText('Extension seconds')
  fireEvent.change(input, { target: { value: '1.5' } })
  fireEvent.click(screen.getByRole('button', { name: 'Confirm' }))
  expect(screen.getByRole('alert')).toHaveTextContent(
    'Enter whole seconds from 1 to 316224000'
  )
  expect(post).not.toHaveBeenCalled()
  fireEvent.change(input, { target: { value: '172800' } })
  fireEvent.click(screen.getByRole('button', { name: 'Confirm' }))
  await waitFor(() => expect(changed).toHaveBeenCalledOnce())
  expect(post).toHaveBeenCalledWith(
    '/api/subscription/admin/user_subscriptions/23/extend',
    { seconds: 172800 },
    { signal: expect.any(AbortSignal) }
  )
})

it('retires an in-flight adjustment when the selected user changes', async () => {
  const user = userEvent.setup()
  vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data: String(url).endsWith('/plans') ? [] : [{ subscription }],
    },
  }))
  let resolve!: (value: unknown) => void
  const post = vi.spyOn(api, 'post').mockImplementation(
    () =>
      new Promise((done) => {
        resolve = done
      })
  )
  const changed = vi.fn()
  const view = render(
    <UserSubscriptionsDialog
      open
      onOpenChange={vi.fn()}
      user={{ id: 8 }}
      onSuccess={changed}
    />
  )
  await user.click(await screen.findByRole('button', { name: 'Actions' }))
  await user.click(
    await screen.findByRole('menuitem', { name: 'Extend subscription' })
  )
  await user.click(screen.getByRole('button', { name: 'Confirm' }))
  await waitFor(() => expect(post).toHaveBeenCalledOnce())
  const signal = post.mock.calls[0][2]?.signal
  view.rerender(
    <UserSubscriptionsDialog
      open
      onOpenChange={vi.fn()}
      user={{ id: 9 }}
      onSuccess={changed}
    />
  )
  expect(signal?.aborted).toBe(true)
  await act(async () => resolve({ data: { success: true } }))
  expect(changed).not.toHaveBeenCalled()
  expect(post).toHaveBeenCalledOnce()
})

it('keeps a real failed result open without refreshing or reporting success', async () => {
  vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: false, message: 'subscription has an active refund hold' },
  })
  const changed = vi.fn(async () => {})
  const close = vi.fn()
  render(
    <SubscriptionAdjustmentDialog
      action={{ type: 'extend', subscription }}
      onClose={close}
      onChanged={changed}
    />
  )
  fireEvent.click(screen.getByRole('button', { name: 'Confirm' }))
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Confirm' })).toBeEnabled()
  )
  expect(changed).not.toHaveBeenCalled()
  expect(close).not.toHaveBeenCalled()
})
