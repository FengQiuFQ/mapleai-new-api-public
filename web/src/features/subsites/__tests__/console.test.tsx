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
import { webcrypto } from 'node:crypto'

import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import {
  prepareSubsiteAction,
  subsiteWrite,
  type SubsiteUserAccess,
} from '../api'
import { subsiteFormSchema } from '../components/form-schema'
import { Subsites } from '../index'

const verification = vi.hoisted(() => ({
  cancel: vi.fn(),
  requestVerification: vi.fn(async () => ({ proof_token: 'bound-proof' })),
}))
vi.mock('@/features/auth/secure-verification', () => ({
  useSecureVerification: () => ({ ...verification, dialogProps: {} }),
  SecureVerificationDialog: () => null,
}))
vi.mock('../channels', () => ({ SelfOperatedChannelsSection: () => null }))
vi.mock('../security', () => ({ SubsiteSecurityPanel: () => null }))

const site = {
  id: 7,
  owner_user_id: 1,
  status: 'active',
  revision: 4,
  site_name: 'Tenant Alpha',
  site_subtitle: '',
  logo_url: '',
  contact_url: '',
  footer_text: '',
  model_plaza_description: '',
  show_main_announcements: true,
  show_self_operated_monitor: false,
  usage_ranking_public_enabled: false,
  commission_freeze_days: 7,
  daily_transfer_limit: 1000,
  group_auto_sync: false,
  group_auto_sync_rule: {
    enabled: false,
    visibility: 'show',
    pricing_mode: 'percent',
    pricing_value: 0,
  },
}

function renderConsole(overrides: Record<string, unknown> = {}) {
  const responses: Record<string, unknown> = {
    '/api/subsite/mine': site,
    '/api/subsite-admin/overview': { total_users: 3 },
    '/api/subsite-admin/redeem-codes?p=1&page_size=25': [],
    '/api/subsite-admin/groups': {
      revision: 4,
      items: [
        {
          id: 2,
          route: 'route-a',
          display_name: 'GPT',
          description: 'Primary',
          enabled: true,
          rate_multiplier: 1.5,
          sort_order: 2,
        },
      ],
    },
    '/api/subsite-admin/assignable-groups': [
      { route: 'route-a', enabled: true, min_rate_multiplier: 0.8 },
    ],
    '/api/subsite/application/status': null,
    ...overrides,
  }
  vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
    if (!(url in responses)) throw new Error(`Unexpected GET ${url}`)
    return { data: { success: true, data: responses[url] } }
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <Subsites />
    </QueryClientProvider>
  )
  return client
}

beforeEach(() => vi.stubGlobal('crypto', webcrypto))
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  verification.requestVerification.mockClear()
  verification.cancel.mockClear()
})

it('forwards the operation cancellation to the actual write transport', async () => {
  const request = vi
    .spyOn(api, 'request')
    .mockResolvedValue({ data: { success: true, data: true } })
  const controller = new AbortController()
  await subsiteWrite(
    { method: 'put', path: '/subsite-admin/brand', body: {} },
    '{}',
    'fixture-proof',
    controller.signal
  )
  expect(request).toHaveBeenCalledWith(
    expect.objectContaining({
      signal: controller.signal,
      singleUseAuthorization: true,
      data: '{}',
    })
  )
})

it('reads the owner overview without creating resources or changing finances', async () => {
  const write = vi.spyOn(api, 'request')
  renderConsole()
  expect(await screen.findByText('Tenant Alpha')).toBeInTheDocument()
  expect(await screen.findByText('3')).toBeInTheDocument()
  expect(write).not.toHaveBeenCalled()
  expect(verification.requestVerification).not.toHaveBeenCalled()
})

it('cancels a user policy read when leaving its page and ignores its late response', async () => {
  const user = userEvent.setup()
  renderConsole({
    '/api/subsite-admin/users?p=1&page_size=25': {
      items: [
        {
          id: 14,
          username: 'Fixture user',
          email: '',
          quota: 100,
          used_quota: 0,
          status: 1,
        },
      ],
      total: 1,
    },
  })
  const normalRead = vi.mocked(api.get).getMockImplementation()
  if (!normalRead) {
    throw new Error('Fixture reader is missing')
  }
  let finish!: (value: {
    data: { success: boolean; data: SubsiteUserAccess }
  }) => void
  let signal: AbortSignal | undefined
  const delayed = new Promise<{
    data: { success: boolean; data: SubsiteUserAccess }
  }>((resolve) => {
    finish = resolve
  })
  vi.mocked(api.get).mockImplementation((url, config) => {
    if (url.endsWith('/users/14/policy')) {
      signal = config?.signal as AbortSignal | undefined
      return delayed
    }
    return normalRead(url, config)
  })
  await user.click(await screen.findByRole('tab', { name: 'Users' }))
  await user.click(await screen.findByRole('button', { name: 'Access policy' }))
  await user.click(screen.getByRole('tab', { name: 'Overview' }))
  expect(signal?.aborted).toBe(true)
  await act(async () => {
    finish({
      data: {
        success: true,
        data: {
          restrict: true,
          routes: ['private-previous-route'],
          balance_disabled: false,
          rates: [],
        },
      },
    })
    await delayed
  })
  expect(
    screen.queryByRole('dialog', { name: 'User access policy' })
  ).not.toBeInTheDocument()
  expect(screen.queryByText('private-previous-route')).not.toBeInTheDocument()
})

it('saves a display change using its canonical route and current revision', async () => {
  const user = userEvent.setup()
  const write = vi
    .spyOn(api, 'request')
    .mockResolvedValue({ data: { success: true, data: true } })
  renderConsole()
  await user.click(await screen.findByRole('tab', { name: 'Groups' }))
  await user.click(await screen.findByRole('button', { name: 'Edit' }))
  await user.clear(screen.getByLabelText('Display name'))
  await user.type(screen.getByLabelText('Display name'), 'GPT 中文')
  await user.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() => expect(write).toHaveBeenCalled())
  const request = write.mock.calls[0][0]
  expect(request.url).toBe('/api/subsite-admin/groups')
  const body = JSON.parse(String(request.data))
  expect(body).toMatchObject({
    revision: 4,
    items: [
      {
        route: 'route-a',
        display_name: 'GPT 中文',
        rate_multiplier: 1.5,
        enabled: true,
        sort_order: 2,
      },
    ],
  })
})

it('issues hash-bound codes once and keeps raw code responses out of the mutation cache', async () => {
  const user = userEvent.setup()
  const write = vi.spyOn(api, 'request').mockResolvedValue({
    data: { success: true, data: { codes: ['mrc-private-once'] } },
  })
  const client = renderConsole()
  await user.click(await screen.findByRole('tab', { name: 'Redemption Codes' }))
  await user.click(
    await screen.findByRole('button', { name: 'Issue redemption codes' })
  )
  await user.click(screen.getByRole('button', { name: 'Save changes' }))
  expect(await screen.findByText('mrc-private-once')).toBeInTheDocument()
  const request = write.mock.calls[0][0]
  expect(request).toMatchObject({
    url: '/api/subsite-admin/redeem-codes',
    singleUseAuthorization: true,
    headers: { 'X-Security-Proof': 'bound-proof' },
  })
  const expected = await prepareSubsiteAction(JSON.parse(String(request.data)))
  expect(request.data).toBe(expected.wire)
  expect(verification.requestVerification).toHaveBeenCalledWith({
    scope: 'subsite.manage',
    context: {
      subsite_id: 7,
      action: 'redeem_issue',
      target_id: 0,
      revision: 0,
      digest: expected.digest,
    },
  })
  expect(client.getMutationCache().getAll()).toHaveLength(0)
  expect(
    JSON.stringify(
      client
        .getQueryCache()
        .getAll()
        .map((query) => query.state.data)
    )
  ).not.toContain('mrc-private-once')
})

it('keeps a suspended owner console readable while disabling mutations', async () => {
  const user = userEvent.setup()
  renderConsole({ '/api/subsite/mine': { ...site, status: 'suspended' } })
  await user.click(await screen.findByRole('tab', { name: 'Brand settings' }))
  expect(await screen.findByRole('button', { name: 'Edit' })).toBeDisabled()
})

it('transfers to the exact full user ID and binds the proof to the submitted amount and reference', async () => {
  const user = userEvent.setup()
  const write = vi.spyOn(api, 'request').mockResolvedValue({
    data: { success: true, data: { idempotent_replay: false } },
  })
  renderConsole({
    '/api/subsite-admin/wallet': { available_commission: 1000 },
    '/api/subsite-admin/commission-ledger?p=1&page_size=25': [],
    '/api/subsite-admin/balance-transfers?p=1&page_size=25': [],
  })
  await user.click(
    await screen.findByRole('tab', { name: 'Commission and transfers' })
  )
  await user.click(
    await screen.findByRole('button', { name: 'Transfer balance to a user' })
  )
  await user.clear(screen.getByLabelText('User ID'))
  await user.type(screen.getByLabelText('User ID'), '1000001')
  await user.clear(screen.getByLabelText('Quota units'))
  await user.type(screen.getByLabelText('Quota units'), '550')
  const reference = (
    screen.getByLabelText('Transfer reference') as HTMLInputElement
  ).value
  await user.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() => expect(write).toHaveBeenCalledOnce())
  const request = write.mock.calls[0][0]
  expect(request.url).toBe('/api/subsite-admin/balance-transfers')
  expect(JSON.parse(String(request.data))).toEqual({
    user_id: 1000001,
    quota: 550,
    reference,
  })
  const expected = await prepareSubsiteAction(JSON.parse(String(request.data)))
  expect(request.data).toBe(expected.wire)
  expect(verification.requestVerification).toHaveBeenCalledWith({
    scope: 'subsite.manage',
    context: {
      subsite_id: 7,
      action: 'transfer',
      target_id: 1000001,
      revision: 0,
      digest: expected.digest,
    },
  })
})

it('shows pending application status without offering duplicate submissions', async () => {
  renderConsole({
    '/api/subsite/mine': null,
    '/api/subsite/application/status': {
      self_apply_enabled: true,
      auto_approve: false,
      min_total_recharged: 500,
      balance_fee: 188,
      total_recharged: 0,
      spendable_balance: 0,
      qualification_mode: 'balance_fee',
      required_fee_quota: 94000000,
      can_apply: false,
      block_reason: 'already_applied',
      policy_revision: 1,
      application: {
        status: 'pending',
        site_name: 'Pending site',
        reason: 'A new site',
        review_note: '',
      },
    },
  })
  expect(await screen.findByText('Application submitted')).toBeInTheDocument()
  expect(screen.getByText('A new site')).toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Apply for a subsite' })
  ).not.toBeInTheDocument()
})

it('takes an existing owner from opening guidance directly to group setup', async () => {
  renderConsole()
  await userEvent.click(
    await screen.findByRole('button', { name: 'Set up groups' })
  )
  expect(screen.getByRole('tab', { name: 'Groups' })).toHaveAttribute(
    'aria-selected',
    'true'
  )
  expect(await screen.findByRole('button', { name: 'Add group' })).toBeVisible()
})

it('shows a platform-managed domain without manual proof or delete controls', async () => {
  renderConsole({
    '/api/subsite-admin/domains': {
      items: [
        {
          id: 3,
          domain: 's7.mapleai.dev',
          status: 'pending',
          managed: true,
          verify_token: 'not-for-display',
          cert_status: 'pending',
        },
      ],
      cname_target: 'ingress.example',
    },
  })
  await userEvent.click(await screen.findByRole('tab', { name: 'Domains' }))
  expect(await screen.findByText('Managed domain')).toBeVisible()
  expect(screen.queryByRole('button', { name: 'Delete' })).toBeNull()
  expect(screen.queryByRole('button', { name: 'Add domain' })).toBeNull()
  expect(screen.queryByText('maple-verify=not-for-display')).toBeNull()
  expect(screen.queryByText('ingress.example')).toBeNull()
})

it('validates exact options, finite prices and integer quotas before making a request', () => {
  const schema = subsiteFormSchema([
    { name: 'quota', label: 'Quota', type: 'number', min: 1, integer: true },
    { name: 'rate', label: 'Rate', type: 'number', min: 0.0001 },
    {
      name: 'mode',
      label: 'Mode',
      options: [{ value: 'show', label: 'Show' }],
    },
  ])
  expect(
    schema.safeParse({ quota: '1.5', rate: '1', mode: 'show' }).success
  ).toBe(false)
  expect(
    schema.safeParse({ quota: '2', rate: 'Infinity', mode: 'show' }).success
  ).toBe(false)
  expect(
    schema.safeParse({ quota: '2', rate: '0.5', mode: 'tampered' }).success
  ).toBe(false)
  expect(
    schema.safeParse({ quota: '2', rate: '0.5', mode: 'show' }).success
  ).toBe(true)
})
