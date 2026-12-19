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
import i18next from 'i18next'
import { toast } from 'sonner'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { mapStatusDataToConfig } from '@/lib/status-query'
import { useSystemConfigStore } from '@/stores/system-config-store'

import {
  buildKey,
  disposeKeysPages,
  renderKeysPage,
  testI18n,
} from './keys-page-harness'

const GROUPS = {
  default: { desc: 'Standard access', ratio: 1 },
  vip: { desc: 'Priority access', ratio: 0.5 },
}

beforeEach(() => {
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  localStorage.clear()
})

it.each([false, true])(
  'only configured existing-key groups show the Fast notice (mobile: %s)',
  async (mobile) => {
    await renderKeysPage({
      mobile,
      groups: { ...GROUPS, vip: { ...GROUPS.vip, free_fast_enabled: true } },
      keys: [buildKey(), buildKey({ id: 8, name: 'fast-key', group: 'vip' })],
    })
    const standard = await screen.findByRole(mobile ? 'article' : 'row', {
      name: /production/,
    })
    const fast = await screen.findByRole(mobile ? 'article' : 'row', {
      name: /fast-key/,
    })
    expect(
      standard.querySelector('[data-slot="free-fast-availability"]')
    ).toBeNull()
    expect(
      fast.querySelector('[data-slot="free-fast-availability"]')
    ).toBeVisible()
  }
)

afterEach(async () => {
  toast.dismiss()
  disposeKeysPages()
  localStorage.clear()
  useSystemConfigStore.setState(useSystemConfigStore.getInitialState(), true)
  await testI18n.changeLanguage('en')
  await i18next.changeLanguage('en')
})

it('shows converted overseas rates in existing keys and their group menu while keeping route IDs', async () => {
  useSystemConfigStore
    .getState()
    .setConfig(mapStatusDataToConfig({ english_usd_display_enabled: true }))
  const { put } = await renderKeysPage({
    status: { english_usd_display_enabled: true },
    groups: {
      default: {
        desc: 'Overseas route',
        ratio: 0.068,
        original_ratio: 0.136,
        platform: 'openai',
      },
      domestic: { desc: 'Domestic route', ratio: 0.3, platform: 'deepseek' },
    },
    keys: [buildKey()],
  })
  const row = within(await screen.findByRole('row', { name: /production/ }))
  expect(await row.findByText('0.02x', { selector: 'del' })).toBeVisible()
  expect(row.getByText('0.01x', { selector: 'strong' })).toBeVisible()
  await userEvent
    .setup()
    .click(row.getByRole('button', { name: /Change group/ }))
  const overseas = within(
    await screen.findByRole('option', { name: /Overseas route/ })
  )
  expect(overseas.getByText('0.01x', { selector: 'strong' })).toBeVisible()
  expect(
    await screen.findByRole('option', { name: /Domestic route/ })
  ).toHaveTextContent('0.3x Multiplier')
  await userEvent
    .setup()
    .click(screen.getByRole('option', { name: /Domestic route/ }))
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith(
      '/api/token/',
      expect.objectContaining({ id: 7, group: 'domestic' })
    )
  )
})

it.each([false, true])(
  'keeps an existing hidden-route key description and Fast notice without offering the route (mobile: %s)',
  async (mobile) => {
    const user = userEvent.setup()
    await renderKeysPage({
      mobile,
      groups: GROUPS,
      keys: [
        buildKey({
          group: 'old-route',
          group_display: {
            label: 'GPT',
            desc: 'Existing route details',
            platform: 'openai',
            free_fast_enabled: true,
          },
        }),
      ],
    })
    const row = await screen.findByRole(mobile ? 'article' : 'row', {
      name: /production/,
    })
    expect(within(row).getByText('Existing route details')).toBeVisible()
    expect(
      row.querySelector('[data-slot="free-fast-availability"]')
    ).toBeVisible()
    const trigger = within(row).getByRole('button', {
      name: 'Change group: GPT',
    })
    expect(trigger).not.toHaveTextContent('old-route')
    await user.click(trigger)
    expect(
      await screen.findByRole('option', { name: /Standard access/ })
    ).toBeVisible()
    expect(
      screen.queryByRole('option', { name: /Existing route details/ })
    ).toBeNull()
  }
)

it.each([false, true])(
  'shows each existing key description without opening its menu (mobile: %s)',
  async (mobile) => {
    const description = 'Standard access\nDetailed conditions <b>as text</b>.'
    await renderKeysPage({
      mobile,
      groups: { ...GROUPS, default: { desc: description, ratio: 1 } },
      keys: [
        buildKey(),
        buildKey({ id: 8, name: 'secondary' }),
        buildKey({ id: 9, name: 'priority', group: 'vip' }),
      ],
    })
    for (const name of ['production', 'secondary']) {
      const item = within(
        await screen.findByRole(mobile ? 'article' : 'row', {
          name: new RegExp(name),
        })
      )
      const detail = item.getByText(/Detailed conditions/)
      expect(detail).toBeVisible()
      expect(detail.textContent).toBe(description)
      expect(detail).toHaveClass('whitespace-pre-line', 'wrap-anywhere')
      expect(detail).not.toHaveClass('sr-only', 'truncate')
      expect(detail.querySelector('b')).toBeNull()
    }
    const other = within(
      screen.getByRole(mobile ? 'article' : 'row', { name: /priority/ })
    )
    expect(other.getByText('Priority access')).toBeVisible()
    expect(other.queryByText(/Detailed conditions/)).toBeNull()
    expect(screen.queryByRole('option')).toBeNull()
  }
)

it.each([false, true])(
  'shows a lower account price next to an existing key (mobile: %s)',
  async (mobile) => {
    await renderKeysPage({
      mobile,
      groups: {
        default: { desc: 'Standard', ratio: 0.13, original_ratio: 0.15 },
      },
      keys: [buildKey()],
    })
    const item = within(
      await screen.findByRole(mobile ? 'article' : 'row', {
        name: /production/,
      })
    )
    const original = await item.findByText('0.15x', { selector: 'del' })
    expect(original).toBeVisible()
    expect(original.parentElement).toHaveTextContent(/^0[.]15x\s*0[.]13x$/)
    expect(item.getByText('0.13x', { selector: 'strong' })).toBeVisible()
  }
)

it('formats both prices in the active locale without losing small rates', async () => {
  await renderKeysPage({
    groups: {
      default: { desc: 'Standard', ratio: 0.001, original_ratio: 0.004 },
    },
    keys: [buildKey()],
  })
  expect(await screen.findByText('0.004x', { selector: 'del' })).toBeVisible()
  await act(async () => {
    await testI18n.changeLanguage('fr')
  })
  expect(await screen.findByText('0,004x', { selector: 'del' })).toBeVisible()
  expect(screen.getByText('0,001x', { selector: 'strong' })).toBeVisible()
})

it('shows the discount for an inherited user group without changing the key route', async () => {
  await renderKeysPage({
    groups: {
      default: {
        desc: 'Standard',
        ratio: 0.13,
        original_ratio: 0.15,
        inherited: true,
      },
    },
    keys: [buildKey({ group: '' })],
  })
  const item = within(await screen.findByRole('row', { name: /production/ }))
  expect(await item.findByText('0.13x', { selector: 'strong' })).toBeVisible()
  expect(item.getByText('Inherited')).toBeVisible()
})

it('refreshes the existing key description from the administrator group catalog', async () => {
  const groups = { default: { desc: 'Before update', ratio: 1 } }
  const { client } = await renderKeysPage({
    groups,
    keys: [
      buildKey({
        group_display: { label: 'Saved label', desc: 'Saved description' },
      }),
    ],
  })
  const row = within(await screen.findByRole('row', { name: /production/ }))
  expect(row.getByText('Before update')).toBeVisible()
  expect(row.queryByText('Saved description')).toBeNull()

  groups.default.desc = 'After update\nSame catalog, new description'
  await act(async () => {
    await client.invalidateQueries({ queryKey: ['user-groups'] })
  })

  const detail = await row.findByText(/Same catalog/)
  expect(detail.textContent).toBe(groups.default.desc)
  expect(row.queryByText('Before update')).toBeNull()
})

it('localizes built-in Auto labels, descriptions and rate captions without changing the routing value', async () => {
  testI18n.addResourceBundle('zh', 'translation', {
    Auto: '自动',
    Multiplier: '倍率',
    'Automatic routing': '自动路由',
  })
  await testI18n.changeLanguage('zh')
  await renderKeysPage({
    groups: {
      auto: { desc: 'Automatic routing', ratio: 'auto' },
      default: { desc: 'Configured description', ratio: 0.4 },
    },
    keys: [
      buildKey({ group: 'auto', auto_groups: ['vip', 'default'] }),
      buildKey({ id: 8, name: 'numeric' }),
    ],
  })
  const row = within(await screen.findByRole('row', { name: /production/ }))
  const trigger = row.getByRole('button', { name: 'Change group: 自动' })
  expect(trigger).toHaveAttribute('data-api-key-group', 'auto')
  expect(row.getByText('自动路由')).toBeVisible()
  expect(trigger).not.toHaveTextContent('auto')
  expect(
    screen.getByRole('button', { name: 'Change group: default' })
  ).toHaveTextContent('0.4x 倍率')
})

it('shows the group of a key with its ratio on one badge', async () => {
  await renderKeysPage({ groups: GROUPS })
  const row = within(await screen.findByRole('row', { name: /production/ }))

  const group = row.getByRole('button', { name: 'Change group: default' })
  expect(group).toHaveTextContent('default')
  expect(group).toHaveTextContent('1x')
})

it('labels a key that follows the user group as inherited', async () => {
  await renderKeysPage({ groups: GROUPS, keys: [buildKey({ group: '' })] })
  const row = within(await screen.findByRole('row', { name: /production/ }))

  const group = row.getByRole('button', { name: 'Change group: User Group' })
  expect(group).toHaveTextContent('Inherited')
})

it('moves a key to the group picked from its badge and keeps the rest of the key', async () => {
  const user = userEvent.setup()
  const { put } = await renderKeysPage({
    groups: GROUPS,
    keys: [buildKey({ allow_ips: '192.0.2.1', expired_time: 1_900_000_000 })],
  })
  await screen.findByText('production')

  await user.click(
    screen.getByRole('button', { name: 'Change group: default' })
  )
  await user.click(await screen.findByRole('option', { name: /Priority/ }))

  await waitFor(() =>
    expect(put).toHaveBeenCalledWith(
      '/api/token/',
      expect.objectContaining({
        id: 7,
        name: 'production',
        group: 'vip',
        remain_quota: 40_000_000,
        unlimited_quota: false,
        expired_time: 1_900_000_000,
        allow_ips: '192.0.2.1',
        cross_group_retry: false,
      })
    )
  )
  expect(await screen.findByText('Group changed')).toBeVisible()
  const group = await screen.findByRole('button', {
    name: 'Change group: vip',
  })
  expect(group).toHaveTextContent('0.5x')
})

it('mobile group switching shows the full multiline description and keeps the menu within the viewport', async () => {
  const user = userEvent.setup()
  const description = 'Priority access\nDetailed conditions for this route.'
  await renderKeysPage({
    mobile: true,
    groups: { ...GROUPS, vip: { desc: description, ratio: 0.5 } },
  })
  await user.click(
    await screen.findByRole('button', { name: 'Change group: default' })
  )
  const option = await screen.findByRole('option', {
    name: /Detailed conditions/,
  })
  const detail = option.querySelector('[data-slot="group-description"]')
  expect(detail?.textContent).toBe(description)
  expect(detail).toHaveClass('whitespace-pre-line', 'wrap-anywhere')
  expect(option.closest('[data-slot="popover-content"]')).toHaveClass(
    'max-w-[calc(100vw-2rem)]'
  )
})

it('keeps the group and shows the reason when the change is refused', async () => {
  const user = userEvent.setup()
  const { put } = await renderKeysPage({ groups: GROUPS })
  await screen.findByText('production')
  put.mockResolvedValueOnce({
    data: { success: false, message: 'This group is not available' },
  })

  await user.click(
    screen.getByRole('button', { name: 'Change group: default' })
  )
  await user.click(await screen.findByRole('option', { name: /Priority/ }))

  expect(await screen.findByText('This group is not available')).toBeVisible()
  expect(
    screen.getByRole('button', { name: 'Change group: default' })
  ).toBeEnabled()
  expect(screen.queryByText('Group changed')).not.toBeInTheDocument()
})

it('sends nothing when the current group is picked again', async () => {
  const user = userEvent.setup()
  const { put } = await renderKeysPage({ groups: GROUPS })
  await screen.findByText('production')

  await user.click(
    screen.getByRole('button', { name: 'Change group: default' })
  )
  await user.click(await screen.findByRole('option', { name: /Standard/ }))

  await waitFor(() => expect(screen.queryByRole('option')).toBeNull())
  expect(put).not.toHaveBeenCalled()
})
