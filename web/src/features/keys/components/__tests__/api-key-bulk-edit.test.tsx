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
import { act, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { buildKey, disposeKeysPages, renderKeysPage } from './keys-page-harness'

beforeEach(() => {
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
})

afterEach(() => {
  disposeKeysPages()
  useAuthStore.getState().auth.reset()
})

async function openBulk() {
  const user = userEvent.setup()
  await renderKeysPage({
    keys: [
      buildKey(),
      buildKey({ id: 8, name: 'staging' }),
      buildKey({ id: 9, name: 'third' }),
    ],
  })
  await screen.findByRole('row', { name: /production/ })
  await user.click(await screen.findByRole('checkbox', { name: 'Select all' }))
  await user.click(
    await screen.findByRole('button', { name: 'Edit selected API keys' })
  )
  const dialog = await screen.findByRole('dialog', {
    name: 'Edit selected API keys',
  })
  return { user, dialog }
}

it('sends only selected fields and preserves zero/false while displaying each exact result', async () => {
  const patch = vi
    .spyOn(api, 'patch')
    .mockResolvedValueOnce({
      data: {
        success: true,
        data: buildKey({ remain_quota: 0, unlimited_quota: false }),
      },
    })
    .mockResolvedValueOnce({
      data: { success: false, message: 'concurrent policy rejected' },
    })
    .mockRejectedValueOnce(new Error('connection interrupted'))
  const { user, dialog } = await openBulk()
  await user.click(
    within(dialog).getByRole('checkbox', { name: /Remaining quota/ })
  )
  await user.click(
    within(dialog).getByRole('button', { name: 'Apply selected fields' })
  )
  const results = await within(dialog).findByRole('list', {
    name: 'Update results',
  })
  await waitFor(() =>
    expect(within(results).getAllByRole('listitem')).toHaveLength(3)
  )
  expect(results).toHaveTextContent('production · Updated')
  expect(results).toHaveTextContent('staging · Failed')
  expect(results).toHaveTextContent('third · Result unknown')
  expect(patch).toHaveBeenCalledTimes(3)
  for (const [url, body, config] of patch.mock.calls) {
    expect(['/api/token/7', '/api/token/8', '/api/token/9']).toContain(url)
    expect(body).toEqual({ remain_quota: 0, unlimited_quota: false })
    expect(config).toEqual(
      expect.objectContaining({
        signal: expect.any(AbortSignal),
        singleUseAuthorization: true,
      })
    )
  }
  expect(
    within(dialog).getByRole('button', { name: 'Apply selected fields' })
  ).toBeDisabled()
})

it.each(['actor change', 'dialog close'])(
  'stops the rest of a batch after %s and never applies a late result',
  async (retirement) => {
    let finish!: (value: unknown) => void
    const patch = vi.spyOn(api, 'patch').mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          finish = resolve
        })
    )
    const { user, dialog } = await openBulk()
    await user.click(within(dialog).getByRole('checkbox', { name: 'Status' }))
    await user.click(
      within(dialog).getByRole('button', { name: 'Apply selected fields' })
    )
    await waitFor(() => expect(patch).toHaveBeenCalledTimes(1))
    const signal = patch.mock.calls[0][2]?.signal
    if (retirement === 'actor change') {
      await act(async () => {
        useAuthStore
          .getState()
          .auth.setUser({ id: 99, subsite_id: 9, username: 'next', role: 1 })
      })
    } else {
      await user.click(
        within(dialog).getAllByRole('button', { name: 'Close' })[0]
      )
    }
    expect(signal?.aborted).toBe(true)
    await act(async () => {
      finish({ data: { success: true, data: buildKey() } })
    })
    expect(patch).toHaveBeenCalledTimes(1)
    expect(
      screen.queryByRole('list', { name: 'Update results' })
    ).not.toBeInTheDocument()
  }
)

it('does not interpret a missing successful receipt as an explicit rejection', async () => {
  const patch = vi
    .spyOn(api, 'patch')
    .mockResolvedValue({ data: { success: true } })
  const { user, dialog } = await openBulk()
  await user.click(within(dialog).getByRole('checkbox', { name: 'Status' }))
  await user.click(
    within(dialog).getByRole('button', { name: 'Apply selected fields' })
  )
  await waitFor(() =>
    expect(within(dialog).getAllByText(/· Result unknown/)).toHaveLength(3)
  )
  expect(patch).toHaveBeenCalledTimes(3)
})
