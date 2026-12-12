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
import { toast } from 'sonner'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import zh from '@/i18n/locales/zh.json'
import { useAuthStore } from '@/stores/auth-store'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import {
  buildKey,
  claimExistingKey,
  disposeKeysPages,
  renderKeysPage,
  REVEALED_KEY,
  testI18n,
} from './keys-page-harness'

beforeEach(() => {
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  localStorage.clear()
  useSystemConfigStore
    .getState()
    .setConfig({ currency: { ...DEFAULT_CURRENCY_CONFIG } })
})

afterEach(() => {
  toast.dismiss()
  disposeKeysPages()
  useAuthStore.getState().auth.reset()
  localStorage.clear()
})

it('lists a key under the page columns with its count beside the title', async () => {
  await renderKeysPage({
    keys: [
      buildKey({
        model_limits_enabled: true,
        model_limits: 'model-alpha,model-beta',
        allow_ips: '192.0.2.1',
      }),
    ],
  })
  await screen.findByText('production')

  for (const name of [
    'Name',
    'API Key',
    'Group',
    'Usage',
    'Overview',
    'Expires',
    'Status',
    'Created',
    'Actions',
  ]) {
    expect(screen.getByRole('columnheader', { name })).toBeInTheDocument()
  }
  const row = screen.getByRole('row', { name: /production/ })
  expect(within(row).getByText('sk-demo********1234')).toBeVisible()
  expect(
    within(row).getByRole('button', { name: 'Change group: default' })
  ).toHaveTextContent('1x')
  expect(within(row).getByText('2 models')).toBeVisible()
  expect(within(row).getByText('1 IP(s)')).toBeVisible()
  expect(within(row).getByText('Never')).toBeVisible()
  expect(within(row).getByText('Enabled')).toBeVisible()
  expect(
    within(screen.getByRole('heading', { name: /API Keys/ })).getByText('1')
  ).toBeVisible()
})

it('keeps the last-used column in the columns menu until it is switched on', async () => {
  const user = userEvent.setup()
  await renderKeysPage({ keys: [buildKey({ accessed_time: 0 })] })
  await screen.findByText('production')
  expect(
    screen.queryByRole('columnheader', { name: 'Last Used' })
  ).not.toBeInTheDocument()

  await user.click(screen.getByRole('button', { name: 'View' }))
  await user.click(
    await screen.findByRole('menuitemcheckbox', { name: 'Last Used' })
  )

  expect(
    await screen.findByRole('columnheader', { name: 'Last Used' })
  ).toBeInTheDocument()
  expect(
    within(screen.getByRole('row', { name: /production/ })).getByText(
      'Never used'
    )
  ).toBeVisible()
})

it('shows the spend in total and how much of a limited quota is gone as a bar', async () => {
  await renderKeysPage()
  const row = within(await screen.findByRole('row', { name: /production/ }))

  expect(row.getByText('Total').parentElement).toHaveTextContent('$120')
  expect(row.getByText('$120 / $200')).toBeVisible()
  expect(row.getByRole('progressbar', { name: 'Quota used' })).toHaveAttribute(
    'aria-valuenow',
    '60'
  )
})

it('leaves the quota bar out for a key without a quota limit', async () => {
  await renderKeysPage({ keys: [buildKey({ unlimited_quota: true })] })
  const row = within(await screen.findByRole('row', { name: /production/ }))

  expect(row.getByText('Total').parentElement).toHaveTextContent('$120')
  expect(row.queryByRole('progressbar')).not.toBeInTheDocument()
})

it.each([
  { case: 'an enabled key', key: {}, label: 'Enabled' },
  { case: 'a disabled key', key: { status: 2 }, label: 'Disabled' },
  { case: 'an expired key', key: { status: 3 }, label: 'Expired' },
  { case: 'an exhausted key', key: { status: 4 }, label: 'Exhausted' },
  {
    case: 'an enabled key past its expiry',
    key: { expired_time: 1_700_000_100 },
    label: 'Expired',
  },
  {
    case: 'an enabled key with no quota left',
    key: { remain_quota: 0 },
    label: 'Exhausted',
  },
])('labels the status of $case as $label', async (scenario) => {
  await renderKeysPage({ keys: [buildKey(scenario.key)] })
  const row = within(await screen.findByRole('row', { name: /production/ }))

  expect(row.getByText(scenario.label)).toBeVisible()
})

it('offers refresh, columns, the setup guide and a single create action', async () => {
  const user = userEvent.setup()
  const { get } = await renderKeysPage()
  await screen.findByText('production')

  expect(
    screen.getByRole('button', { name: 'Agent setup guide' })
  ).toHaveAttribute('href', '/connect')
  expect(screen.getAllByRole('button', { name: 'Create key' })).toHaveLength(1)

  const listRequests = () =>
    get.mock.calls.filter(
      ([url]) =>
        url.startsWith('/api/token/?') || url.startsWith('/api/token/search')
    ).length
  const before = listRequests()
  await user.click(screen.getByRole('button', { name: 'Refresh' }))
  await waitFor(() => expect(listRequests()).toBe(before + 1))

  await user.click(screen.getByRole('button', { name: 'Create key' }))
  expect(
    await screen.findByRole('dialog', { name: 'Create API Key' })
  ).toBeVisible()
})

it('hides a column from the columns menu and ignores visibility saved for the previous layout', async () => {
  localStorage.setItem(
    'api-keys:column-visibility',
    JSON.stringify({ created_time: false, expired_time: false })
  )
  const user = userEvent.setup()
  await renderKeysPage()
  await screen.findByText('production')
  expect(
    screen.getByRole('columnheader', { name: 'Created' })
  ).toBeInTheDocument()
  expect(
    screen.getByRole('columnheader', { name: 'Expires' })
  ).toBeInTheDocument()

  await user.click(screen.getByRole('button', { name: 'View' }))
  await user.click(
    await screen.findByRole('menuitemcheckbox', { name: 'Overview' })
  )
  await waitFor(() =>
    expect(
      screen.queryByRole('columnheader', { name: 'Overview' })
    ).not.toBeInTheDocument()
  )
  expect(
    screen.getByRole('columnheader', { name: 'Usage' })
  ).toBeInTheDocument()
})

it('invites creating the first key when there is none yet', async () => {
  const user = userEvent.setup()
  await renderKeysPage({ keys: [] })

  expect(await screen.findByText('No API keys yet')).toBeVisible()
  expect(screen.queryByRole('table')).not.toBeInTheDocument()
  const createButtons = screen.getAllByRole('button', { name: 'Create key' })
  expect(createButtons).toHaveLength(2)
  await user.click(createButtons[1])
  expect(
    await screen.findByRole('dialog', { name: 'Create API Key' })
  ).toBeVisible()
})

it("adds each key's rolling 24-hour spend from the scoped log observation endpoint", async () => {
  const { get } = await renderKeysPage({
    keys: [buildKey(), buildKey({ id: 8, name: 'staging' })],
    usageRows: [{ token_id: 7, quota: 750_000 }],
  })

  const production = await screen.findByRole('row', { name: /production/ })
  await waitFor(() =>
    expect(
      within(production).getByText('Last 24 hours').parentElement
    ).toHaveTextContent('$1.5')
  )
  const staging = screen.getByRole('row', { name: /staging/ })
  expect(
    within(staging).getByText('Last 24 hours').parentElement
  ).toHaveTextContent('$0')
  expect(
    get.mock.calls.filter(([url]) => url === '/api/token/usage-24h')
  ).toHaveLength(1)
})

it('still measures rolling logs when hourly dashboard collection is disabled', async () => {
  const { get } = await renderKeysPage({
    status: { enable_data_export: false },
  })
  const row = await screen.findByRole('row', { name: /production/ })

  expect(within(row).getByText('Total')).toBeVisible()
  expect(within(row).getByText('Last 24 hours')).toBeVisible()
  expect(get).toHaveBeenCalledWith(
    '/api/token/usage-24h',
    expect.objectContaining({ signal: expect.any(AbortSignal) })
  )
})

it('pauses bulk copy while a selected key preview is loading', async () => {
  const user = userEvent.setup()
  const { get } = await renderKeysPage()
  await screen.findByText('production')
  await user.click(screen.getByRole('checkbox', { name: 'Select all' }))
  const bulk = await screen.findByRole('button', { name: 'Copy selected keys' })
  let release!: () => void
  const gate = new Promise<void>((done) => {
    release = done
  })
  get.mockImplementationOnce(async () => {
    await gate
    return { data: { success: true, data: buildKey() } }
  })
  await user.click(screen.getByRole('button', { name: 'Copy API key' }))
  expect(bulk).toBeDisabled()
  await act(async () => release())
  await screen.findByRole('dialog', { name: 'Copy API key' })
  await user.keyboard('{Escape}')
  await waitFor(() => expect(bulk).toBeEnabled())
})

it.each([true, false])(
  'fetches a full key only on explicit copy and honors permission success=%s',
  async (success) => {
    const user = userEvent.setup()
    const { post } = await renderKeysPage()
    await screen.findByText('production')
    const original = post.getMockImplementation()
    if (!original) {
      throw new Error('Expected the key transport fixture')
    }
    post.mockImplementation((url, ...args) =>
      !success && url.endsWith('/key')
        ? Promise.resolve({
            data: { success: false, message: 'Verification required' },
          })
        : original(url, ...args)
    )
    const copy = vi.spyOn(navigator.clipboard, 'writeText').mockResolvedValue()

    await user.click(screen.getByRole('button', { name: 'More actions' }))
    expect(post).not.toHaveBeenCalled()
    await user.keyboard('{Escape}')

    await user.click(screen.getByRole('button', { name: 'Copy API key' }))
    await claimExistingKey(user)
    await waitFor(() =>
      expect(post).toHaveBeenCalledWith(
        '/api/token/7/key',
        '{}',
        expect.objectContaining({ singleUseAuthorization: true })
      )
    )
    if (success) {
      await waitFor(() =>
        expect(copy).toHaveBeenCalledWith(`sk-${REVEALED_KEY}`)
      )
      const preview = within(
        await screen.findByRole('dialog', { name: 'Copy API key' })
      )
      expect(
        preview.getByRole('textbox', { name: 'Full API Key' })
      ).toHaveValue(`sk-${REVEALED_KEY}`)
      expect(
        preview.queryByRole('button', { name: 'Rotate key' })
      ).not.toBeInTheDocument()
    } else {
      await screen.findByText('Verification required')
      expect(copy).not.toHaveBeenCalled()
    }
    expect(screen.getByText('sk-demo********1234')).toBeVisible()
    expect(
      screen.queryByRole('dialog', { name: 'Key security' })
    ).not.toBeInTheDocument()
  }
)

it.each([false, true])(
  'copy on a hash-only row offers an explicit replacement without copying a mask (mobile=%s)',
  async (mobile) => {
    const user = userEvent.setup()
    const { post } = await renderKeysPage({
      mobile,
      keys: [
        buildKey({ legacy_key_available: false, has_sealed_secret: false }),
      ],
    })
    const copy = vi.spyOn(navigator.clipboard, 'writeText').mockResolvedValue()
    await user.click(
      await screen.findByRole('button', { name: 'Copy API key' })
    )
    const dialog = within(
      await screen.findByRole('dialog', { name: 'Copy API key' })
    )
    expect(dialog.queryByRole('textbox')).not.toBeInTheDocument()
    await user.click(dialog.getByRole('button', { name: 'Rotate key' }))
    expect(
      await screen.findByText(
        'The old key stops working and its encrypted copy is deleted. Save the new key immediately.'
      )
    ).toBeVisible()
    expect(copy).not.toHaveBeenCalled()
    expect(post).not.toHaveBeenCalled()
  }
)

it('keeps the key masked until it is opened, then reveals it through the key request', async () => {
  const user = userEvent.setup()
  const { post } = await renderKeysPage()
  await screen.findByText('production')
  expect(post).not.toHaveBeenCalled()
  expect(screen.queryByDisplayValue(`sk-${REVEALED_KEY}`)).toBeNull()

  await user.click(screen.getByRole('button', { name: 'sk-demo********1234' }))
  await claimExistingKey(user)

  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/api/token/7/key',
      '{}',
      expect.objectContaining({ singleUseAuthorization: true })
    )
  )
  expect(await screen.findByDisplayValue(`sk-${REVEALED_KEY}`)).toBeVisible()
  expect(post).toHaveBeenCalledTimes(3)
})

it('shows every fact of a key as a card instead of a table on phones', async () => {
  testI18n.addResourceBundle('zh', 'translation', zh.translation)
  await testI18n.changeLanguage('zh')
  try {
    await renderKeysPage({ mobile: true })
    const card = within(
      await screen.findByRole('article', { name: 'production' })
    )

    expect(screen.queryByRole('table')).not.toBeInTheDocument()
    expect(card.getByText('sk-demo********1234')).toBeInTheDocument()
    expect(card.getByText('default')).toBeInTheDocument()
    expect(card.getByText('1x 倍率')).toBeInTheDocument()
    expect(card.getByText('$120 / $200')).toBeInTheDocument()
    for (const label of [
      'Models',
      'Last Used',
      'Created',
      'Expires',
      'Enabled',
    ] as const) {
      expect(card.getByText(zh.translation[label])).toBeInTheDocument()
    }
    expect(
      card.getByRole('button', { name: zh.translation['Disable'] })
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: zh.translation['View'] })
    ).not.toBeInTheDocument()
  } finally {
    await testI18n.changeLanguage('en')
  }
})

it('opens the complete model and IP restrictions of a key by tapping them', async () => {
  const user = userEvent.setup()
  await renderKeysPage({
    mobile: true,
    keys: [
      buildKey({
        name: 'production-with-a-long-key-name',
        model_limits_enabled: true,
        model_limits: 'model-alpha,model-beta-with-a-long-name',
        allow_ips: '192.0.2.1\n2001:db8::1',
      }),
    ],
  })
  await screen.findByText('production-with-a-long-key-name')

  await user.click(screen.getByRole('button', { name: /Models: 2 model/ }))
  let details = await screen.findByRole('dialog')
  expect(within(details).getByText('model-alpha')).toBeVisible()
  expect(within(details).getByText('model-beta-with-a-long-name')).toBeVisible()
  await user.keyboard('{Escape}')
  await user.click(screen.getByRole('button', { name: /IP Restriction: 2 IP/ }))
  details = await screen.findByRole('dialog')
  expect(within(details).getByText('192.0.2.1')).toBeVisible()
  expect(within(details).getByText('2001:db8::1')).toBeVisible()
})

it('switching tenants hides the previous tenant list while the new request is pending', async () => {
  const auth = useAuthStore.getState().auth
  auth.setUser({ id: 1, username: 'fixture', role: 1, subsite_id: 0 })
  const { get } = await renderKeysPage()
  await screen.findByText('production')
  const original = get.getMockImplementation()
  if (!original) throw new Error('Expected the page gateway fixture')
  let resolve!: (value: {
    data: {
      success: boolean
      data: { items: ReturnType<typeof buildKey>[]; total: number }
    }
  }) => void
  const pending = new Promise<{
    data: {
      success: boolean
      data: { items: ReturnType<typeof buildKey>[]; total: number }
    }
  }>((done) => {
    resolve = done
  })
  get.mockImplementation(async (url) =>
    url.startsWith('/api/token/?') ? pending : original(url)
  )

  act(() => {
    auth.setUser({ id: 1, username: 'fixture', role: 1, subsite_id: 7 })
  })

  expect(screen.queryByText('production')).not.toBeInTheDocument()
  await act(async () => {
    resolve({
      data: {
        success: true,
        data: { items: [buildKey({ name: 'tenant-seven' })], total: 1 },
      },
    })
  })
  expect(await screen.findByText('tenant-seven')).toBeVisible()
  expect(screen.queryByText('production')).not.toBeInTheDocument()
})
