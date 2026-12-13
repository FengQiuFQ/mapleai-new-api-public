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
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { toast } from 'sonner'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import * as agents from '@/features/connect/lib/agents'

import {
  buildKey,
  disposeKeysPages,
  renderKeysPage,
  REVEALED_KEY,
} from './keys-page-harness'

beforeEach(() => {
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  localStorage.clear()
})

afterEach(() => {
  toast.dismiss()
  disposeKeysPages()
  localStorage.clear()
})

it('offers use, import, switch, edit and delete directly and one menu for the rest', async () => {
  const user = userEvent.setup()
  await renderKeysPage()
  const row = within(await screen.findByRole('row', { name: /production/ }))

  for (const name of [
    'Use key',
    'Import to CC Switch',
    'Disable',
    'Edit',
    'Delete',
  ]) {
    expect(row.getByRole('button', { name })).toBeVisible()
  }

  await user.click(row.getByRole('button', { name: 'More actions' }))
  const menu = within(await screen.findByRole('menu'))
  expect(
    menu.getByRole('menuitem', { name: 'Copy Connection Info' })
  ).toBeVisible()
  for (const name of ['Use key', 'Import to CC Switch', 'Edit', 'Delete']) {
    expect(menu.queryByRole('menuitem', { name })).toBeNull()
  }
})

it('disables an enabled key without ever requesting the full key', async () => {
  const user = userEvent.setup()
  const { put, post } = await renderKeysPage()
  await screen.findByText('production')

  await user.click(screen.getByRole('button', { name: 'Disable' }))

  await waitFor(() =>
    expect(put).toHaveBeenCalledWith('/api/token/?status_only=true', {
      id: 7,
      status: 2,
    })
  )
  expect(await screen.findByRole('button', { name: 'Enable' })).toBeVisible()
  expect(
    within(screen.getByRole('row', { name: /production/ })).getByText(
      'Disabled'
    )
  ).toBeVisible()
  expect(post).not.toHaveBeenCalled()
})

it('offers Enable on a disabled key and turns it back on', async () => {
  const user = userEvent.setup()
  const { put } = await renderKeysPage({ keys: [buildKey({ status: 2 })] })
  await screen.findByText('production')
  expect(screen.queryByRole('button', { name: 'Disable' })).toBeNull()

  await user.click(screen.getByRole('button', { name: 'Enable' }))

  await waitFor(() =>
    expect(put).toHaveBeenCalledWith('/api/token/?status_only=true', {
      id: 7,
      status: 1,
    })
  )
  expect(await screen.findByRole('button', { name: 'Disable' })).toBeVisible()
})

it('keeps a key expired and shows the reason when the server refuses to enable it', async () => {
  const user = userEvent.setup()
  const { put } = await renderKeysPage({
    keys: [buildKey({ status: 3, expired_time: 1_700_000_100 })],
  })
  await screen.findByText('production')
  put.mockResolvedValueOnce({
    data: { success: false, message: 'The key has expired' },
  })

  await user.click(screen.getByRole('button', { name: 'Enable' }))

  expect(await screen.findByText('The key has expired')).toBeVisible()
  const row = within(screen.getByRole('row', { name: /production/ }))
  expect(row.getByText('Expired')).toBeVisible()
  expect(row.getByRole('button', { name: 'Enable' })).toBeEnabled()
})

it('asks for confirmation before deleting and leaves the key alone on cancel', async () => {
  const user = userEvent.setup()
  const { remove } = await renderKeysPage()
  await screen.findByText('production')

  await user.click(screen.getByRole('button', { name: 'Delete' }))
  const dialog = await screen.findByRole('alertdialog', {
    name: 'Are you sure?',
  })
  expect(within(dialog).getByText('production')).toBeVisible()
  expect(remove).not.toHaveBeenCalled()

  await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))

  await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
  expect(remove).not.toHaveBeenCalled()
  expect(screen.getByRole('row', { name: /production/ })).toBeVisible()
})

it('deletes the key once the confirmation is accepted', async () => {
  const user = userEvent.setup()
  const { remove } = await renderKeysPage()
  await screen.findByText('production')

  await user.click(screen.getByRole('button', { name: 'Delete' }))
  const dialog = await screen.findByRole('alertdialog', {
    name: 'Are you sure?',
  })
  await user.click(within(dialog).getByRole('button', { name: 'Delete' }))

  await waitFor(() => expect(remove).toHaveBeenCalledWith('/api/token/7/'))
  expect(await screen.findByText('No API keys yet')).toBeVisible()
  expect(screen.queryByRole('alertdialog')).toBeNull()
})

it('opens the edit form for the key from its Edit action', async () => {
  const user = userEvent.setup()
  await renderKeysPage()
  await screen.findByText('production')

  await user.click(screen.getByRole('button', { name: 'Edit' }))

  const dialog = await screen.findByRole('dialog', { name: 'Edit API Key' })
  expect(await within(dialog).findByDisplayValue('production')).toBeVisible()
})

it('opens the client setup for a key only after its reveal request succeeds', async () => {
  const user = userEvent.setup()
  const { post } = await renderKeysPage()
  await screen.findByText('production')
  expect(post).not.toHaveBeenCalled()

  await user.click(screen.getByRole('button', { name: 'Use key' }))

  const dialog = await screen.findByRole('dialog', { name: /Use key/ })
  expect(post).toHaveBeenCalledWith(
    '/api/token/7/key',
    {},
    expect.objectContaining({
      singleUseAuthorization: true,
    })
  )
  expect(post).toHaveBeenCalledTimes(1)
  expect(within(dialog).getByText('production')).toBeVisible()
  expect(dialog).not.toHaveTextContent(REVEALED_KEY)
})

it('does not open the client setup when the reveal request is refused', async () => {
  const user = userEvent.setup()
  const { post } = await renderKeysPage()
  await screen.findByText('production')
  post.mockResolvedValue({
    data: { success: false, message: 'Verification required' },
  })

  await user.click(screen.getByRole('button', { name: 'Use key' }))

  expect(await screen.findByText('Verification required')).toBeVisible()
  expect(screen.queryByRole('dialog', { name: /Use key/ })).toBeNull()
})

it('directly imports a usable model into CC Switch without a security dialog', async () => {
  const build = vi
    .spyOn(agents, 'buildCcSwitchImportUrl')
    .mockReturnValue('#cc-test')
  const user = userEvent.setup()
  const { post } = await renderKeysPage()
  await screen.findByText('production')

  await user.click(screen.getByRole('button', { name: 'Import to CC Switch' }))
  await waitFor(() =>
    expect(build).toHaveBeenCalledWith(
      'claude',
      expect.objectContaining({
        apiKey: `sk-${REVEALED_KEY}`,
        model: 'claude-sonnet-4-6',
      })
    )
  )
  expect(screen.queryByRole('dialog')).toBeNull()
  expect(post).toHaveBeenCalledWith(
    '/api/token/7/key',
    {},
    expect.objectContaining({ singleUseAuthorization: true })
  )
})

it('imports an auto-group key using the highest available GPT version instead of a review-only model', async () => {
  const build = vi
    .spyOn(agents, 'buildCcSwitchImportUrl')
    .mockReturnValue('#cc-test')
  const user = userEvent.setup()
  const { get } = await renderKeysPage({ keys: [buildKey({ group: 'auto' })] })
  const originalGet = get.getMockImplementation()
  if (!originalGet) throw new Error('Keys page gateway fixture is missing')
  get.mockImplementation(async (...args) => {
    if (args[0] === '/api/token/7?view=models') {
      return {
        data: {
          success: true,
          data: [
            'codex-auto-review',
            'gpt-6.1-sol',
            'gpt-6.2-sol',
            'gpt-6.3-astra',
          ],
        },
      }
    }
    return originalGet(...args)
  })
  await screen.findByText('production')
  await user.click(screen.getByRole('button', { name: 'Import to CC Switch' }))
  await waitFor(() =>
    expect(build).toHaveBeenCalledWith(
      'codex',
      expect.objectContaining({ model: 'gpt-6.3-astra' })
    )
  )
  expect(screen.queryByRole('dialog')).toBeNull()
})
