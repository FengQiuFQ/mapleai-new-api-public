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
import { createHash, webcrypto } from 'node:crypto'

import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { AdminSubsites } from '../admin'

const verification = vi.hoisted(() => ({
  cancel: vi.fn(),
  requestVerification: vi.fn(async () => ({ proof_token: 'fixture-proof' })),
}))
vi.mock('@/features/auth/secure-verification', () => ({
  useSecureVerification: () => ({ ...verification, dialogProps: {} }),
  SecureVerificationDialog: () => null,
}))
afterEach(() => vi.unstubAllGlobals())

it('lets a platform administrator configure the actual markup limit with its current revision', async () => {
  vi.stubGlobal('crypto', webcrypto)
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: [
        {
          id: 7,
          revision: 4,
          owner_user_id: 1,
          status: 'active',
          site_name: 'Fixture site',
          commission_freeze_days: 7,
          daily_transfer_limit: 1000,
          max_markup_ratio: 3,
          rebate_mode: 'hybrid',
          auto_approve_domains: false,
          admin_note: '',
        },
      ],
    },
  })
  const request = vi
    .spyOn(api, 'request')
    .mockResolvedValue({ data: { success: true, data: true } })
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <AdminSubsites />
    </QueryClientProvider>
  )
  fireEvent.click(await screen.findByRole('button', { name: 'Policy' }))
  fireEvent.change(screen.getByLabelText('Maximum group rate multiplier'), {
    target: { value: '2.25' },
  })
  fireEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() => expect(request).toHaveBeenCalledTimes(1))
  const call = request.mock.calls[0][0]
  expect(call.url).toBe('/api/admin/subsites/7/policy')
  expect(JSON.parse(String(call.data))).toMatchObject({
    revision: 4,
    max_markup_ratio: 2.25,
    commission_freeze_days: 7,
  })
  expect(verification.requestVerification).toHaveBeenCalledWith(
    expect.objectContaining({
      scope: 'subsite.manage',
      context: expect.objectContaining({
        action: 'policy',
        subsite_id: 7,
        revision: 4,
      }),
    })
  )
})

it('saves opening rules with bound security proof and the policy revision without changing existing subsite policies', async () => {
  vi.stubGlobal('crypto', webcrypto)
  vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data: String(url).includes('application-policy')
        ? {
            self_apply_enabled: true,
            auto_approve: true,
            min_total_recharged: 500,
            balance_fee: 188,
            revision: 2,
          }
        : [],
    },
  }))
  const request = vi
    .spyOn(api, 'request')
    .mockResolvedValue({ data: { success: true, data: true } })
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <AdminSubsites />
    </QueryClientProvider>
  )
  fireEvent.click(screen.getByRole('tab', { name: 'Opening rules' }))
  fireEvent.change(await screen.findByLabelText('Opening fee (USD credits)'), {
    target: { value: '99' },
  })
  fireEvent.click(screen.getByRole('switch', { name: 'Automatic approval' }))
  fireEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() => expect(request).toHaveBeenCalledTimes(1))
  const call = request.mock.calls[0][0]
  expect(call.url).toBe('/api/admin/subsites/application-policy')
  expect(JSON.parse(String(call.data))).toEqual({
    self_apply_enabled: true,
    auto_approve: false,
    min_total_recharged: 500,
    balance_fee: 99,
    revision: 2,
  })
  expect(verification.requestVerification).toHaveBeenLastCalledWith({
    scope: 'subsite.manage',
    context: expect.objectContaining({
      subsite_id: 0,
      action: 'policy',
      target_id: 0,
      revision: 2,
    }),
  })
})

it('refreshes conflicting opening rules for review and only retries after another administrator submission', async () => {
  vi.stubGlobal('crypto', webcrypto)
  let revision = 2
  vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data: String(url).includes('application-policy')
        ? {
            self_apply_enabled: true,
            auto_approve: true,
            min_total_recharged: 500,
            balance_fee: revision === 2 ? 188 : 120,
            revision,
          }
        : [],
    },
  }))
  const request = vi.spyOn(api, 'request').mockImplementation(async () => {
    if (revision === 2) {
      revision = 3
      throw {
        isAxiosError: true,
        response: {
          status: 409,
          data: {
            message: 'Subsite opening rules changed. Refresh and try again.',
          },
        },
      }
    }
    return { data: { success: true, data: true } }
  })
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <AdminSubsites />
    </QueryClientProvider>
  )
  fireEvent.click(screen.getByRole('tab', { name: 'Opening rules' }))
  const fee = await screen.findByLabelText('Opening fee (USD credits)')
  fireEvent.change(fee, { target: { value: '99' } })
  fireEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() => {
    expect(screen.getByLabelText('Opening fee (USD credits)')).toHaveValue(120)
  })
  expect(request).toHaveBeenCalledTimes(1)
  expect(screen.getByRole('button', { name: 'Save changes' })).toBeDisabled()
  fireEvent.change(screen.getByLabelText('Opening fee (USD credits)'), {
    target: { value: '110' },
  })
  fireEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() => expect(request).toHaveBeenCalledTimes(2))
  expect(JSON.parse(String(request.mock.calls[1][0].data))).toMatchObject({
    revision: 3,
    balance_fee: 110,
  })
})

it.each([
  ['domain', 'failed', 'pending'],
  ['email', 'ready', 'failed'],
  ['email', 'ready', 'uncertain'],
] as const)(
  'retries %s for %s preparation and %s delivery with the current revision and bound security proof',
  async (target, initialStatus, initialEmailStatus) => {
    vi.stubGlobal('crypto', webcrypto)
    let status: string = initialStatus
    let emailStatus: string = initialEmailStatus
    vi.spyOn(api, 'get').mockImplementation(async () => ({
      data: {
        success: true,
        data: [
          {
            id: 7,
            revision: 4,
            owner_user_id: 1,
            site_name: 'Waiting site',
            status: 'active',
            fulfillment: {
              status,
              domain: 's7.mapleai.dev',
              public_url:
                initialStatus === 'ready' ? 'https://s7.mapleai.dev/' : '',
              domain_status: initialStatus === 'ready' ? 'active' : 'pending',
              groups_initialized: true,
              group_count: 2,
              email_status: emailStatus,
              last_error: '',
            },
          },
        ],
      },
    }))
    const request = vi.spyOn(api, 'request').mockImplementation(async () => {
      if (target === 'domain') status = 'provisioning'
      else emailStatus = 'sent'
      return { data: { success: true, data: true } }
    })
    render(
      <QueryClientProvider
        client={
          new QueryClient({ defaultOptions: { queries: { retry: false } } })
        }
      >
        <AdminSubsites />
      </QueryClientProvider>
    )
    fireEvent.click(
      await screen.findByRole('button', { name: 'Opening progress' })
    )
    if (target === 'domain') {
      expect(
        screen.getByRole('button', { name: 'Retry opening email' })
      ).toBeDisabled()
    }
    const retry = screen.getByRole('button', {
      name: target === 'domain' ? 'Retry domain setup' : 'Retry opening email',
    })
    expect(retry).toBeEnabled()
    fireEvent.click(retry)
    await waitFor(() => expect(request).toHaveBeenCalledTimes(1))
    expect(JSON.parse(String(request.mock.calls[0][0].data))).toEqual({
      revision: 4,
      target,
    })
    expect(request.mock.calls[0][0].url).toBe(
      '/api/admin/subsites/7/fulfillment/retry'
    )
    expect(request.mock.calls[0][0].headers).toMatchObject({
      'X-Security-Proof': 'fixture-proof',
    })
    expect(verification.requestVerification).toHaveBeenLastCalledWith({
      scope: 'subsite.manage',
      context: expect.objectContaining({
        subsite_id: 7,
        action: 'fulfillment_retry',
        target_id: 0,
        revision: 4,
        digest: createHash('sha256')
          .update(String(request.mock.calls[0][0].data))
          .digest('hex'),
      }),
    })
    if (target === 'domain') {
      expect(
        await screen.findByRole('heading', { name: 'Preparing your subsite' })
      ).toBeVisible()
    } else {
      expect(
        await within(screen.getByRole('dialog')).findByText(
          'Opening email sent'
        )
      ).toBeVisible()
      expect(
        screen.queryByRole('button', { name: 'Retry opening email' })
      ).toBeNull()
    }
    expect(
      screen.queryByRole('button', { name: 'Retry domain setup' })
    ).toBeNull()
  }
)

it('saves the server-provided automatic setup, email and group rules without inventing a domain suffix', async () => {
  vi.stubGlobal('crypto', webcrypto)
  vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data: String(url).includes('application-policy')
        ? {
            self_apply_enabled: true,
            auto_approve: false,
            min_total_recharged: 620,
            balance_fee: 75,
            revision: 6,
            auto_provision_enabled: true,
            managed_domain_suffix: 'mapleai.dev',
            opening_email_enabled: true,
            default_group_auto_sync_rule: {
              enabled: true,
              visibility: 'show',
              pricing_mode: 'percent',
              pricing_value: 5,
            },
          }
        : [],
    },
  }))
  const request = vi
    .spyOn(api, 'request')
    .mockResolvedValue({ data: { success: true, data: true } })
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <AdminSubsites />
    </QueryClientProvider>
  )
  fireEvent.click(screen.getByRole('tab', { name: 'Opening rules' }))
  expect(
    await screen.findByLabelText('Managed subdomain suffix')
  ).toHaveAttribute('readonly')
  fireEvent.change(screen.getByLabelText('Pricing value'), {
    target: { value: '7.5' },
  })
  fireEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() => expect(request).toHaveBeenCalledTimes(1))
  expect(JSON.parse(String(request.mock.calls[0][0].data))).toMatchObject({
    revision: 6,
    balance_fee: 75,
    managed_domain_suffix: 'mapleai.dev',
    auto_provision_enabled: true,
    opening_email_enabled: true,
    default_group_auto_sync_rule: {
      enabled: true,
      visibility: 'show',
      pricing_mode: 'percent',
      pricing_value: 7.5,
    },
  })
})
