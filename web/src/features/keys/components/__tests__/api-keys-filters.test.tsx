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
import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { buildKey, disposeKeysPages, renderKeysPage } from './keys-page-harness'

const KEYS = [
  buildKey({ id: 7, name: 'production', group: 'default', status: 1 }),
  buildKey({
    id: 8,
    name: 'staging',
    key: 'test********5678',
    group: 'vip',
    status: 2,
  }),
]
const GROUPS = {
  default: { desc: 'Default', ratio: 1 },
  vip: { desc: 'VIP', ratio: 0.5 },
}
// The search box waits for typing to pause before it asks the server.
const AFTER_TYPING = { timeout: 3000 }

function searchRequests(
  get: Awaited<ReturnType<typeof renderKeysPage>>['get']
) {
  return get.mock.calls
    .map(([url]) => url)
    .filter((url) => url.startsWith('/api/token/search'))
    .map((url) => new URL(url, 'http://gateway.test').searchParams)
}

beforeEach(() => {
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  localStorage.clear()
})

afterEach(() => {
  disposeKeysPages()
  localStorage.clear()
})

it('narrows the list to keys with the chosen status', async () => {
  const user = userEvent.setup()
  await renderKeysPage({ keys: KEYS, groups: GROUPS })
  await screen.findByText('production')
  expect(screen.getByText('staging')).toBeVisible()

  await user.click(screen.getByRole('combobox', { name: 'Status' }))
  await user.click(await screen.findByRole('option', { name: 'Disabled' }))

  await waitFor(() =>
    expect(screen.queryByText('production')).not.toBeInTheDocument()
  )
  expect(screen.getByText('staging')).toBeVisible()
  expect(screen.getByRole('combobox', { name: 'Status' })).toHaveTextContent(
    'Disabled'
  )
})

it('asks the server to filter the full key collection by group', async () => {
  const user = userEvent.setup()
  const { get } = await renderKeysPage({ keys: KEYS, groups: GROUPS })
  await screen.findByText('production')
  const requests = get.mock.calls.length

  await user.click(screen.getByRole('combobox', { name: 'Group' }))
  await user.click(await screen.findByRole('option', { name: 'vip' }))

  await waitFor(() =>
    expect(screen.queryByText('production')).not.toBeInTheDocument()
  )
  expect(screen.getByText('staging')).toBeVisible()
  expect(get.mock.calls.length).toBeGreaterThan(requests)
  expect(get.mock.calls.some(([url]) => url.includes('group=vip'))).toBe(true)
})

it('finds group members beyond the first page, including an Auto secondary route', async () => {
  const user = userEvent.setup()
  await renderKeysPage({
    keys: [
      ...Array.from({ length: 20 }, (_, index) =>
        buildKey({ id: index + 1, name: `default-${index}` })
      ),
      buildKey({
        id: 21,
        name: 'secondary-beyond-page',
        group: 'auto',
        auto_groups: ['default', 'vip'],
      }),
      buildKey({ id: 22, name: 'vip-beyond-page', group: 'vip' }),
    ],
    groups: GROUPS,
  })
  await screen.findByText('default-0')
  expect(screen.queryByText('vip-beyond-page')).not.toBeInTheDocument()
  await user.click(screen.getByRole('combobox', { name: 'Group' }))
  await user.click(await screen.findByRole('option', { name: 'vip' }))
  expect(await screen.findByText('vip-beyond-page')).toBeVisible()
  expect(screen.getByText('secondary-beyond-page')).toBeVisible()
  expect(screen.queryByText('default-0')).not.toBeInTheDocument()
})

it('says nothing matches, without a create action, when a filter empties the list', async () => {
  const user = userEvent.setup()
  await renderKeysPage({ keys: KEYS, groups: GROUPS })
  await screen.findByText('production')

  await user.click(screen.getByRole('combobox', { name: 'Status' }))
  await user.click(await screen.findByRole('option', { name: 'Exhausted' }))

  expect(
    await screen.findByText('No records found. Try adjusting your filters.')
  ).toBeVisible()
  expect(screen.getAllByRole('button', { name: 'Create key' })).toHaveLength(1)
})

it('searches key names with plain text', async () => {
  const user = userEvent.setup()
  const { get } = await renderKeysPage({ keys: KEYS, groups: GROUPS })
  await screen.findByText('production')

  await user.type(screen.getByPlaceholderText('Search name or key'), 'staging')

  await waitFor(() => {
    expect(screen.queryByText('production')).not.toBeInTheDocument()
    expect(screen.getByText('staging')).toBeVisible()
  }, AFTER_TYPING)
  const request = searchRequests(get).at(-1)
  expect(request?.get('keyword')).toBe('staging')
  expect(request?.get('token')).toBeNull()
})

it('searches keys instead of names when the text starts like a key', async () => {
  const user = userEvent.setup()
  const { post, get, router, client } = await renderKeysPage({
    keys: KEYS,
    groups: GROUPS,
  })
  await screen.findByText('production')

  await user.type(
    screen.getByPlaceholderText('Search name or key'),
    'sk-test********5678'
  )

  await waitFor(() => {
    expect(screen.queryByText('production')).not.toBeInTheDocument()
    expect(screen.getByText('staging')).toBeVisible()
  }, AFTER_TYPING)
  expect(post).toHaveBeenCalledWith(
    '/api/token/search',
    expect.objectContaining({ token: 'sk-test********5678' }),
    expect.objectContaining({ signal: expect.any(AbortSignal) })
  )
  expect(get.mock.calls.every(([url]) => !url.includes('sk-test'))).toBe(true)
  expect(router.state.location.href).not.toContain('sk-test')
  expect(
    JSON.stringify(
      client
        .getQueryCache()
        .getAll()
        .map((query) => query.queryKey)
    )
  ).not.toContain('sk-test')
})

it('clears the search, the status and the group with Reset', async () => {
  const user = userEvent.setup()
  await renderKeysPage({
    keys: KEYS,
    groups: GROUPS,
    url: '/keys/?filter=staging&status=%5B%222%22%5D',
  })
  await screen.findByText('staging')
  expect(screen.queryByText('production')).not.toBeInTheDocument()
  await user.click(screen.getByRole('combobox', { name: 'Group' }))
  await user.click(await screen.findByRole('option', { name: 'vip' }))

  await user.click(screen.getByRole('button', { name: 'Reset' }))

  expect(await screen.findByText('production')).toBeVisible()
  expect(screen.getByPlaceholderText('Search name or key')).toHaveValue('')
  expect(screen.getByRole('combobox', { name: 'Status' })).toHaveTextContent(
    'All Status'
  )
  expect(screen.getByRole('combobox', { name: 'Group' })).toHaveTextContent(
    'All Groups'
  )
  expect(
    screen.queryByRole('button', { name: 'Reset' })
  ).not.toBeInTheDocument()
})

it('keeps a link from the former key search working by seeding the search box', async () => {
  const { post, router } = await renderKeysPage({
    keys: KEYS,
    groups: GROUPS,
    url: '/keys/?token=test********5678',
  })

  expect(await screen.findByText('staging')).toBeVisible()
  expect(screen.queryByText('production')).not.toBeInTheDocument()
  expect(screen.getByPlaceholderText('Search name or key')).toHaveValue(
    'sk-test********5678'
  )
  expect(post).toHaveBeenCalledWith(
    '/api/token/search',
    expect.objectContaining({ token: 'sk-test********5678' }),
    expect.anything()
  )
  await waitFor(() =>
    expect(router.state.location.href).not.toContain('token=')
  )
})
