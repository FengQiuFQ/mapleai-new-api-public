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
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'
import { DEFAULT_CURRENCY_CONFIG, useSystemConfigStore } from '@/stores/system-config-store'

import { SubsiteOrders } from './index'
import type { SubsiteOrder } from './types'

const actionMock = vi.hoisted(() => ({ run: vi.fn() }))
vi.mock('../hooks/use-subsite-action', () => ({
  useSubsiteAction: () => ({ run: actionMock.run, busy: false, dialogs: null }),
}))

vi.mock('@/components/dialog', () => ({
  Dialog: (props: { open: boolean; title: string; description?: string; children: ReactNode; footer?: ReactNode; onOpenChange: (open: boolean) => void }) => props.open ? (
    <section role='dialog' aria-label={props.title}>
      <h2>{props.title}</h2>
      <p>{props.description}</p>
      {props.children}
      {props.footer}
      <button type='button' onClick={() => props.onOpenChange(false)}>Close detail</button>
    </section>
  ) : null,
}))
vi.mock('@/components/error-state', () => ({
  ErrorState: () => <p role='alert'>Read request failed</p>,
}))

const topup: SubsiteOrder = {
  key: 'topup:7', source_kind: 'topup', source_id: '7', user_id: 42,
  username: 'List customer', status: 'success', created_at: 1796637600,
  completed_at: 1796637601, paid_amount: '12345', refunded_amount: '501',
  display_paid_amount: '123.45', display_refunded_amount: '5.01',
  amount_unit: 'minor', currency_exponent: 2, currency: 'USD',
  credited_quota: 500000, remaining_seconds: 0, refund_supported: true,
  refund_available: false,
}
const subscription: SubsiteOrder = {
  ...topup, key: 'subscription:7', source_kind: 'subscription',
  paid_amount: '70095', display_paid_amount: '700.95',
}

function deferred<T>() {
  let resolve: (value: T) => void = () => undefined
  const promise = new Promise<T>((done) => { resolve = done })
  return { promise, resolve }
}
function identity(userID = 7, subsiteID = 0) {
  useAuthStore.getState().auth.setUser({ id: userID, subsite_id: subsiteID, username: 'owner', role: 1 })
}
function page(items: SubsiteOrder[] = [topup], total = items.length, current = 1) {
  return { data: { success: true, data: { items, total, page: current, page_size: 20 } } }
}
function detail(row = topup) {
  return { data: { success: true, data: { order: { ...row, username: 'Private fresh detail' }, user_balance: 1000000 } } }
}
function context() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: 10000 } } })
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>
  return { client, wrapper }
}
beforeEach(() => {
  identity()
  window.sessionStorage.clear()
  actionMock.run.mockReset().mockResolvedValue(false)
  useSystemConfigStore.getState().setConfig({ currency: { ...DEFAULT_CURRENCY_CONFIG } })
})
afterEach(() => {
  cleanup()
  useAuthStore.getState().auth.reset()
  vi.restoreAllMocks()
})

it('shows authoritative display amounts rather than raw minor units and keeps reads free of writes', async () => {
  const get = vi.spyOn(api, 'get').mockImplementation(async (path: string) => path.includes('?') ? page() : detail())
  const post = vi.spyOn(api, 'post')
  const put = vi.spyOn(api, 'put')
  const remove = vi.spyOn(api, 'delete')
  const { wrapper } = context()
  render(<SubsiteOrders />, { wrapper })
  expect(await screen.findByText('123.45 USD')).toBeInTheDocument()
  expect(screen.queryByText('12345 USD')).not.toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'topup:7' }))
  const dialog = await screen.findByRole('dialog', { name: 'Order details' })
  expect(await within(dialog).findByText('5.01 USD')).toBeInTheDocument()
  expect(within(dialog).queryByText('501 USD')).not.toBeInTheDocument()
  expect(get).toHaveBeenCalledWith('/api/subsite-admin/orders/topup%3A7', { signal: expect.any(AbortSignal) })
  expect(post).not.toHaveBeenCalled()
  expect(put).not.toHaveBeenCalled()
  expect(remove).not.toHaveBeenCalled()
})

it('does not invent display money from a raw amount when the display field is absent', async () => {
  vi.spyOn(api, 'get').mockResolvedValue(page([{ ...topup, display_paid_amount: '', display_refunded_amount: '' }]))
  const { wrapper } = context()
  render(<SubsiteOrders />, { wrapper })
  await screen.findByRole('button', { name: 'topup:7' })
  expect(screen.getByText('—')).toBeInTheDocument()
  expect(screen.queryByText('12345 USD')).not.toBeInTheDocument()
})

it('fetches fresh detail on every open and never restores cached money after that read fails', async () => {
  let detailReads = 0
  vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
    if (path.includes('?')) return page()
    detailReads++
    if (detailReads === 1) return detail()
    throw new Error('fresh detail unavailable')
  })
  const { wrapper } = context()
  render(<SubsiteOrders />, { wrapper })
  fireEvent.click(await screen.findByRole('button', { name: 'topup:7' }))
  await screen.findByText('Private fresh detail (#42)')
  fireEvent.click(screen.getByRole('button', { name: 'Close detail' }))
  fireEvent.click(screen.getByRole('button', { name: 'topup:7' }))
  expect(await screen.findByRole('alert')).toHaveTextContent('Read request failed')
  expect(detailReads).toBe(2)
  expect(screen.queryByText('Private fresh detail (#42)')).not.toBeInTheDocument()
  const dialog = screen.getByRole('dialog', { name: 'Order details' })
  expect(within(dialog).queryByText('123.45 USD')).not.toBeInTheDocument()
  expect(within(dialog).queryByText('5.01 USD')).not.toBeInTheDocument()
})

it('uses kind-qualified order IDs for colliding source IDs and encoded detail paths', async () => {
  const get = vi.spyOn(api, 'get').mockImplementation(async (path: string) => path.includes('?') ? page([topup, subscription]) : detail(subscription))
  const { wrapper } = context()
  render(<SubsiteOrders />, { wrapper })
  await screen.findByRole('button', { name: 'topup:7' })
  fireEvent.click(screen.getByRole('button', { name: 'subscription:7' }))
  await screen.findByText('Private fresh detail (#42)')
  expect(get).toHaveBeenCalledWith('/api/subsite-admin/orders/subscription%3A7', { signal: expect.any(AbortSignal) })
  expect(get.mock.calls.some(([path]) => path === '/api/subsite-admin/orders/7')).toBe(false)
})

it('paginates and resets the page for a kind-qualified search or source kind change', async () => {
  const get = vi.spyOn(api, 'get').mockImplementation(async (path: string) => page(path.includes('p=2') ? [subscription] : [topup], 21, path.includes('p=2') ? 2 : 1))
  const { wrapper } = context()
  render(<SubsiteOrders />, { wrapper })
  await screen.findByRole('button', { name: 'topup:7' })
  fireEvent.click(screen.getByRole('button', { name: 'Next' }))
  await screen.findByRole('button', { name: 'subscription:7' })
  expect(screen.getByRole('button', { name: 'Next' })).toBeDisabled()
  fireEvent.change(screen.getByRole('textbox', { name: 'Search orders by username or order ID' }), { target: { value: 'subscription:7' } })
  await waitFor(() => expect(get).toHaveBeenLastCalledWith('/api/subsite-admin/orders?p=1&page_size=20&kind=&search=subscription%3A7', { signal: expect.any(AbortSignal) }))
  fireEvent.change(screen.getByRole('combobox', { name: 'Order type' }), { target: { value: 'subscription' } })
  await waitFor(() => expect(get).toHaveBeenLastCalledWith('/api/subsite-admin/orders?p=1&page_size=20&kind=subscription&search=subscription%3A7', { signal: expect.any(AbortSignal) }))
})

it('isolates a pending private detail from another tenant attribution', async () => {
  const old = deferred<ReturnType<typeof detail>>()
  let oldSignal: AbortSignal | undefined
  vi.spyOn(api, 'get').mockImplementation(async (path: string, options) => {
    if (path.includes('?')) return page()
    if (useAuthStore.getState().auth.user?.subsite_id === 0) {
      oldSignal = options?.signal as AbortSignal
      return old.promise
    }
    throw new Error('tenant owner scope rejected')
  })
  const { wrapper } = context()
  render(<SubsiteOrders />, { wrapper })
  fireEvent.click(await screen.findByRole('button', { name: 'topup:7' }))
  await waitFor(() => expect(oldSignal).toBeDefined())
  act(() => identity(7, 9))
  await waitFor(() => expect(oldSignal?.aborted).toBe(true))
  await act(async () => { old.resolve(detail()); await old.promise })
  expect(screen.queryByText('Private fresh detail (#42)')).not.toBeInTheDocument()
})

it.each(['user', 'tenant'] as const)('retires old detail when %s changes away and back within one render batch', async (change) => {
  const old = deferred<ReturnType<typeof detail>>()
  let oldSignal: AbortSignal | undefined
  let detailReads = 0
  vi.spyOn(api, 'get').mockImplementation(async (path: string, options) => {
    if (path.includes('?')) return page()
    detailReads++
    if (detailReads === 1) {
      oldSignal = options?.signal as AbortSignal
      return old.promise
    }
    return detail({ ...topup, username: 'Current detail' })
  })
  const { wrapper } = context()
  render(<SubsiteOrders />, { wrapper })
  fireEvent.click(await screen.findByRole('button', { name: 'topup:7' }))
  await waitFor(() => expect(oldSignal).toBeDefined())
  act(() => {
    if (change === 'user') identity(8)
    else identity(7, 9)
    identity()
  })
  await waitFor(() => expect(oldSignal?.aborted).toBe(true))
  await act(async () => { old.resolve(detail()); await old.promise })
  expect(screen.queryByText('Private fresh detail (#42)')).not.toBeInTheDocument()
})
