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
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { toast } from 'sonner'
import { afterEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { GroupCatalogManager } from '../group-catalog-manager'

const i18n = createInstance()
await i18n.use(initReactI18next).init({ lng: 'en', resources: {} })
let client: QueryClient
afterEach(() => {
  client?.clear()
  useAuthStore.getState().auth.reset()
  vi.restoreAllMocks()
})

async function openEditor(
  write = true,
  inspect = true,
  sibling = false,
  superAdmin = false
) {
  useAuthStore.getState().auth.setUser({
    id: 2,
    username: 'administrator',
    role: superAdmin ? 100 : 10,
    permissions: { admin_permissions: { channel: { read: true, write } } },
  })
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        revision: 'current',
        channels: [
          { id: 11, name: 'Main route', group: 'route-a' },
          { id: 12, name: 'Backup route', group: 'route-a,route-b' },
          { id: 13, name: 'Other route', group: 'route-b' },
        ],
        groups: [
          {
            value: 'route-a',
            label: 'Standard',
            default_description: 'Standard access',
            platform: 'openai',
            order: 0,
            hidden: false,
            selectable: true,
            ratio: 1,
          },
          {
            value: 'route-b',
            label: 'Priority',
            platform: 'anthropic',
            order: 0,
            hidden: false,
            selectable: true,
            ratio: 2,
          },
          ...(sibling
            ? [
                {
                  value: 'route-c',
                  label: 'Standard Plus',
                  platform: 'openai',
                  order: 1,
                  hidden: false,
                  selectable: true,
                },
              ]
            : []),
        ],
      },
    },
  })
  client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <I18nextProvider i18n={i18n}>
        <GroupCatalogManager />
      </I18nextProvider>
    </QueryClientProvider>
  )
  fireEvent.click(screen.getByRole('button', { name: 'Group display' }))
  await screen.findByRole('radio', { name: 'OpenAI' })
  fireEvent.click(screen.getByRole('radio', { name: 'OpenAI' }))
  await screen.findByRole('button', { name: 'Edit group Standard' })
  if (inspect) {
    fireEvent.click(screen.getByRole('button', { name: 'Edit group Standard' }))
    await screen.findByDisplayValue('Standard')
  }
}

test('provider categories show channel cards and opening a card edits only that channel', async () => {
  await openEditor(true, false)
  expect(screen.getByRole('radio', { name: 'OpenAI' })).toBeChecked()
  expect(screen.getByText('Standard access')).toBeVisible()
  expect(
    screen.queryByRole('textbox', { name: 'Display name' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Edit group Priority' })
  ).not.toBeInTheDocument()
  fireEvent.click(screen.getByRole('radio', { name: 'Anthropic' }))
  fireEvent.click(screen.getByRole('button', { name: 'Edit group Priority' }))
  expect(screen.getByLabelText('Display name')).toHaveValue('Priority')
  expect(screen.getAllByLabelText('Group description')).toHaveLength(1)
  fireEvent.click(screen.getByRole('button', { name: 'Back to channels' }))
  expect(
    screen.getByRole('button', { name: 'Edit group Priority' })
  ).toBeVisible()
})

test('Cyber monitoring beneath Free Fast saves thresholds and independent notification preferences', async () => {
  await openEditor()
  const put = vi.spyOn(api, 'put').mockResolvedValue({
    data: { success: true, data: { revision: 'saved', groups: [] } },
  })
  expect(screen.queryByLabelText('Counting window (minutes)')).toBeNull()
  fireEvent.click(screen.getByRole('switch', { name: 'Cyber monitoring' }))
  expect(
    screen.getByLabelText('Disable account after this many blocks')
  ).toHaveValue(5)
  fireEvent.change(
    screen.getByLabelText('Disable account after this many blocks'),
    { target: { value: '8' } }
  )
  fireEvent.change(
    screen.getByLabelText('Email every this many blocks (0 disables)'),
    { target: { value: '2' } }
  )
  fireEvent.click(
    screen.getByRole('switch', { name: 'Email when an account is disabled' })
  )
  fireEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() => expect(put).toHaveBeenCalled())
  expect(put.mock.calls[0][1]).toMatchObject({
    groups: [
      expect.objectContaining({
        value: 'route-a',
        cyber_policy: {
          enabled: true,
          ban_threshold: 8,
          window_minutes: 1440,
          notify_every: 2,
          notify_on_ban: false,
        },
      }),
      expect.objectContaining({ value: 'route-b' }),
    ],
  })
})

test.each(['0', ''])(
  'disabling Cyber monitoring recovers an invalid threshold %j and retains valid preferences',
  async (invalid) => {
    await openEditor()
    const put = vi.spyOn(api, 'put').mockResolvedValue({
      data: { success: true, data: { revision: 'saved', groups: [] } },
    })
    fireEvent.click(screen.getByRole('switch', { name: 'Cyber monitoring' }))
    fireEvent.change(
      screen.getByLabelText('Disable account after this many blocks'),
      { target: { value: invalid } }
    )
    fireEvent.change(screen.getByLabelText('Counting window (minutes)'), {
      target: { value: '120' },
    })
    fireEvent.change(
      screen.getByLabelText('Email every this many blocks (0 disables)'),
      { target: { value: '0' } }
    )
    fireEvent.click(
      screen.getByRole('switch', { name: 'Email when an account is disabled' })
    )
    fireEvent.click(screen.getByRole('switch', { name: 'Cyber monitoring' }))
    fireEvent.click(screen.getByRole('button', { name: 'Save changes' }))
    await waitFor(() => expect(put).toHaveBeenCalled())
    expect(put.mock.calls[0][1]).toMatchObject({
      groups: [
        expect.objectContaining({
          value: 'route-a',
          cyber_policy: {
            enabled: false,
            ban_threshold: 5,
            window_minutes: 120,
            notify_every: 0,
            notify_on_ban: false,
          },
        }),
        expect.objectContaining({ value: 'route-b' }),
      ],
    })
  }
)

test('multiple routing channels in one category appear as separate cards and description search is scoped to the category', async () => {
  await openEditor(true, false, true)
  expect(
    screen.getByRole('button', { name: 'Edit group Standard' })
  ).toBeVisible()
  expect(
    screen.getByRole('button', { name: 'Edit group Standard Plus' })
  ).toBeVisible()
  fireEvent.change(screen.getByRole('textbox', { name: 'Search groups' }), {
    target: { value: 'Standard access' },
  })
  expect(
    screen.getByRole('button', { name: 'Edit group Standard' })
  ).toBeVisible()
  expect(
    screen.queryByRole('button', { name: 'Edit group Standard Plus' })
  ).not.toBeInTheDocument()
  fireEvent.change(screen.getByRole('textbox', { name: 'Search groups' }), {
    target: { value: 'missing' },
  })
  expect(screen.getByText('No group found.')).toBeVisible()
})

test('administrator saves multiline descriptions with display settings and reloads the same text', async () => {
  await openEditor()
  const put = vi.spyOn(api, 'put').mockImplementation(async (_url, data) => {
    const result = { data: { success: true, data } }
    vi.mocked(api.get).mockResolvedValue(result)
    return result
  })
  fireEvent.change(screen.getAllByLabelText('Display name')[0], {
    target: { value: 'Standard Main' },
  })
  fireEvent.change(screen.getAllByLabelText('Group description')[0], {
    target: { value: 'Standard access\nRequests use the selected route.' },
  })
  fireEvent.change(
    screen.getAllByRole('combobox', { name: 'Provider category' })[0],
    { target: { value: 'gemini' } }
  )
  fireEvent.change(screen.getAllByLabelText('Display order')[0], {
    target: { value: '10' },
  })
  fireEvent.click(screen.getAllByRole('switch')[0])
  fireEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith('/api/channel/group-catalog', {
      revision: 'current',
      groups: [
        {
          value: 'route-a',
          label: 'Standard Main',
          default_description: 'Standard access',
          description: 'Standard access\nRequests use the selected route.',
          platform: 'gemini',
          order: 10,
          hidden: true,
          selectable: true,
          ratio: 1,
        },
        {
          value: 'route-b',
          label: 'Priority',
          platform: 'anthropic',
          order: 0,
          hidden: false,
          selectable: true,
          ratio: 2,
        },
      ],
    })
  )
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Save changes' })).toBeDisabled()
  )
  expect(screen.getAllByLabelText('Group description')[0]).toHaveValue(
    'Standard access\nRequests use the selected route.'
  )
  fireEvent.click(screen.getByRole('button', { name: 'Reload' }))
  await waitFor(() => expect(api.get).toHaveBeenCalledTimes(2))
  expect(screen.getAllByLabelText('Group description')[0]).toHaveValue(
    'Standard access\nRequests use the selected route.'
  )
  fireEvent.click(screen.getByRole('button', { name: 'Back to channels' }))
  expect(screen.getByRole('radio', { name: 'Other' })).toBeChecked()
  expect(
    screen.getByRole('button', { name: 'Edit group Standard Main' })
  ).toHaveTextContent('Requests use the selected route.')
})

test('administrator configures a custom Fast window and specific channels from this group', async () => {
  await openEditor()
  const put = vi.spyOn(api, 'put').mockImplementation(async (_url, data) => ({
    data: { success: true, data },
  }))
  fireEvent.click(screen.getByRole('switch', { name: 'Free Fast' }))
  expect(screen.getByLabelText('Start time (UTC+8)')).toHaveValue('14:00')
  expect(screen.getByLabelText('End time (UTC+8)')).toHaveValue('17:00')
  fireEvent.change(screen.getByLabelText('Start time (UTC+8)'), {
    target: { value: '22:00' },
  })
  fireEvent.change(screen.getByLabelText('End time (UTC+8)'), {
    target: { value: '02:00' },
  })
  const selector = screen.getByRole('combobox', {
    name: 'All channels in this group',
  })
  fireEvent.click(selector)
  fireEvent.keyDown(selector, { key: 'ArrowDown' })
  fireEvent.click(
    await screen.findByRole('option', { name: 'Main route (#11)' })
  )
  expect(
    screen.queryByRole('option', { name: 'Other route (#13)' })
  ).not.toBeInTheDocument()
  fireEvent.keyDown(selector, { key: 'Escape' })
  fireEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith('/api/channel/group-catalog', {
      revision: 'current',
      groups: expect.arrayContaining([
        expect.objectContaining({
          value: 'route-a',
          free_fast_enabled: true,
          free_fast_start_time: '22:00',
          free_fast_end_time: '02:00',
          free_fast_channel_ids: [11],
        }),
      ]),
    })
  )
})

test('equal Fast boundaries explain the invalid schedule and block saving', async () => {
  await openEditor()
  fireEvent.click(screen.getByRole('switch', { name: 'Free Fast' }))
  fireEvent.change(screen.getByLabelText('Start time (UTC+8)'), {
    target: { value: '17:00' },
  })
  expect(screen.getByRole('alert')).toHaveTextContent(
    'Choose different start and end times.'
  )
  expect(screen.getByRole('button', { name: 'Save changes' })).toBeDisabled()
  fireEvent.click(screen.getByRole('switch', { name: 'Free Fast' }))
  expect(screen.queryByLabelText('Start time (UTC+8)')).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Save changes' })).toBeEnabled()
})

test('clearing an inherited description sends an explicit empty value and the card stays empty', async () => {
  await openEditor()
  const put = vi.spyOn(api, 'put').mockImplementation(async (_url, data) => ({
    data: { success: true, data },
  }))
  fireEvent.change(screen.getByLabelText('Group description'), {
    target: { value: '' },
  })
  fireEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith(
      '/api/channel/group-catalog',
      expect.objectContaining({
        groups: expect.arrayContaining([
          expect.objectContaining({ value: 'route-a', description: '' }),
        ]),
      })
    )
  )
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Save changes' })).toBeDisabled()
  )
  fireEvent.click(screen.getByRole('button', { name: 'Back to channels' }))
  expect(
    screen.getByRole('button', { name: 'Edit group Standard' })
  ).not.toHaveTextContent('Standard access')
})

test('failed save keeps the administrator draft and surfaces the server failure', async () => {
  await openEditor()
  vi.spyOn(api, 'put').mockResolvedValue({
    data: {
      success: false,
      message: 'Group display settings changed. Reload before saving.',
    },
  })
  const errorToast = vi.spyOn(toast, 'error')
  fireEvent.change(screen.getAllByLabelText('Display name')[0], {
    target: { value: 'Unsaved name' },
  })
  fireEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() => expect(errorToast).toHaveBeenCalled())
  expect(screen.getByDisplayValue('Unsaved name')).toBeVisible()
  expect(screen.getByRole('button', { name: 'Save changes' })).toBeEnabled()
})

test('administrator with read permission can inspect settings but editing stays disabled', async () => {
  await openEditor(false)
  expect(screen.getByDisplayValue('Standard')).toBeDisabled()
  expect(screen.getAllByLabelText('Group description')[0]).toBeDisabled()
  expect(screen.getByRole('switch', { name: 'Visible' })).toHaveAttribute(
    'aria-disabled',
    'true'
  )
  expect(screen.getByRole('switch', { name: 'Free Fast' })).toHaveAttribute(
    'aria-disabled',
    'true'
  )
  expect(screen.getByRole('button', { name: 'Save changes' })).toBeDisabled()
})

test('super administrator changes the billing ratio without replacing sibling prices and sees the saved badge', async () => {
  await openEditor(true, true, false, true)
  const put = vi.spyOn(api, 'put').mockImplementation(async (_url, data) => ({
    data: { success: true, data },
  }))
  fireEvent.change(screen.getByRole('spinbutton', { name: 'Group Ratio' }), {
    target: { value: '0.15' },
  })
  fireEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith(
      '/api/channel/group-catalog',
      expect.objectContaining({
        groups: expect.arrayContaining([
          expect.objectContaining({ value: 'route-a', ratio: 0.15 }),
          expect.objectContaining({ value: 'route-b', ratio: 2 }),
        ]),
      })
    )
  )
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Save changes' })).toBeDisabled()
  )
  expect(screen.getByLabelText('Group Ratio')).toHaveValue(0.15)
  fireEvent.click(screen.getByRole('button', { name: 'Back to channels' }))
  expect(
    screen.getByRole('button', { name: 'Edit group Standard' })
  ).toHaveTextContent('0.15x')
})

test('invalid billing ratios prevent saving while an explicit zero is accepted', async () => {
  await openEditor(true, true, false, true)
  const input = screen.getByRole('spinbutton', { name: 'Group Ratio' })
  for (const value of ['-1', '']) {
    fireEvent.change(input, { target: { value } })
    expect(input).toHaveAttribute('aria-invalid', 'true')
    expect(screen.getByRole('button', { name: 'Save changes' })).toBeDisabled()
  }
  fireEvent.change(input, { target: { value: '0' } })
  expect(input).toHaveAttribute('aria-invalid', 'false')
  expect(screen.getByRole('button', { name: 'Save changes' })).toBeEnabled()
})

test('channel editors can read billing ratios but only super administrators can edit them', async () => {
  await openEditor()
  expect(screen.getByRole('spinbutton', { name: 'Group Ratio' })).toBeDisabled()
  expect(
    screen.getByText(/Only the super administrator can change group ratios/)
  ).toBeVisible()
  expect(screen.getByLabelText('Display name')).toBeEnabled()
})
