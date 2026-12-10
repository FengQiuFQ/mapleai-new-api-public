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
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import i18next from 'i18next'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import en from '@/i18n/locales/en.json'
import fr from '@/i18n/locales/fr.json'
import ja from '@/i18n/locales/ja.json'
import ru from '@/i18n/locales/ru.json'
import viLocale from '@/i18n/locales/vi.json'
import zhTW from '@/i18n/locales/zh-TW.json'
import zhCN from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'

import { Subsites } from '../index'

vi.mock('@/features/auth/secure-verification', () => ({
  useSecureVerification: () => ({ cancel: vi.fn(), dialogProps: {} }),
  SecureVerificationDialog: () => null,
}))
vi.mock('@tanstack/react-router', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@tanstack/react-router')>()),
  Link: (props: { to: string; children: React.ReactNode }) => (
    <a href={props.to}>{props.children}</a>
  ),
}))

const eligibility = {
  self_apply_enabled: true,
  auto_approve: true,
  min_total_recharged: 500,
  balance_fee: 188,
  total_recharged: 40,
  spendable_balance: 200,
  qualification_mode: 'balance_fee',
  required_fee_quota: 94000000,
  can_apply: true,
  block_reason: '',
  policy_revision: 3,
  application: null,
}

function renderApplication(overrides: Record<string, unknown> = {}) {
  const status = { ...eligibility, ...overrides }
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/subsite/mine') {
      return { data: { success: true, data: null } }
    }
    if (url === '/api/subsite/application/status') {
      return { data: { success: true, data: status } }
    }
    throw new Error(`Unexpected GET ${String(url)}`)
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <Subsites />
    </QueryClientProvider>
  )
  return status
}

beforeEach(() => vi.stubGlobal('crypto', webcrypto))
afterEach(async () => {
  vi.unstubAllGlobals()
  await i18next.changeLanguage('en')
})

it('shows both qualification cards and an insufficient-balance recharge action without allowing a charge', async () => {
  renderApplication({
    spendable_balance: 13.59,
    can_apply: false,
    block_reason: 'insufficient_balance',
  })
  expect(await screen.findByText('Opening requirements and fees')).toBeVisible()
  expect(screen.getByText('Free with cumulative top-ups')).toBeVisible()
  expect(screen.getByRole('progressbar')).toHaveAttribute('aria-valuenow', '8')
  expect(screen.getByRole('link', { name: 'Top up' })).toHaveAttribute(
    'href',
    '/wallet'
  )
  expect(screen.getByLabelText('Site name')).toBeDisabled()
  expect(
    screen.getByRole('button', { name: /Pay .* and submit application/ })
  ).toBeDisabled()
})

it('submits the reviewed fee and policy revision once with trimmed application values', async () => {
  const request = vi.spyOn(api, 'request').mockResolvedValue({
    data: { success: true, data: { status: 'approved' } },
  })
  renderApplication()
  fireEvent.change(await screen.findByLabelText('Site name'), {
    target: { value: '  Maple Partner  ' },
  })
  fireEvent.change(screen.getByLabelText('Application reason'), {
    target: { value: '  Serve our team  ' },
  })
  fireEvent.click(
    screen.getByRole('button', { name: /Pay .* and submit application/ })
  )
  await waitFor(() => expect(request).toHaveBeenCalledTimes(1))
  const call = request.mock.calls[0][0]
  expect(call.url).toBe('/api/subsite/application')
  expect(JSON.parse(String(call.data))).toEqual({
    site_name: 'Maple Partner',
    reason: 'Serve our team',
    policy_revision: 3,
    expected_fee_quota: 94000000,
  })
})

it('uses the free qualification without requiring a positive wallet balance', async () => {
  const request = vi.spyOn(api, 'request').mockResolvedValue({
    data: { success: true, data: { status: 'approved' } },
  })
  renderApplication({
    qualification_mode: 'cumulative_recharge',
    required_fee_quota: 0,
    total_recharged: 500,
    spendable_balance: 0,
  })
  fireEvent.change(await screen.findByLabelText('Site name'), {
    target: { value: 'Free site' },
  })
  fireEvent.change(screen.getByLabelText('Application reason'), {
    target: { value: 'Community' },
  })
  fireEvent.click(
    screen.getByRole('button', { name: 'Submit free application' })
  )
  await waitFor(() => expect(request).toHaveBeenCalledTimes(1))
  expect(JSON.parse(String(request.mock.calls[0][0].data))).toMatchObject({
    expected_fee_quota: 0,
  })
})

it('keeps a pending application visible and prevents duplicate submissions', async () => {
  renderApplication({
    can_apply: false,
    block_reason: 'already_applied',
    application: {
      id: 1,
      site_name: 'Pending site',
      reason: 'A new site',
      status: 'pending',
      review_note: '',
    },
  })
  expect(await screen.findByText('Application submitted')).toBeVisible()
  expect(screen.getByText('Pending site')).toBeVisible()
  expect(
    screen.queryByRole('textbox', { name: 'Site name' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: /Pay .* and submit application/ })
  ).not.toBeInTheDocument()
})

it('shows a rejected application note and allows a new application with the current rules', async () => {
  renderApplication({
    application: {
      id: 1,
      site_name: 'Old site',
      reason: 'Old reason',
      status: 'rejected',
      review_note: 'Please describe your service',
    },
  })
  expect(await screen.findByText('Please describe your service')).toBeVisible()
  expect(screen.getByLabelText('Site name')).toBeEnabled()
})

it('shows preparation after approval without presenting the assigned domain as an available website', async () => {
  renderApplication({
    can_apply: false,
    block_reason: 'already_applied',
    application: {
      id: 1,
      site_name: 'Approved site',
      status: 'approved',
      fulfillment: {
        status: 'provisioning',
        domain: 's7.mapleai.dev',
        public_url: '',
        domain_status: 'pending',
        groups_initialized: true,
        group_count: 2,
        email_status: 'pending',
      },
    },
  })
  expect(await screen.findByText('Preparing your subsite')).toBeVisible()
  expect(screen.getByText('s7.mapleai.dev')).toBeVisible()
  expect(screen.queryByRole('link', { name: 'Visit subsite' })).toBeNull()
  expect(screen.getByText('Opening email queued')).toBeVisible()
})

it.each([
  [null, 'Opening fee refund pending'],
  ['2026-12-10T08:00:00Z', 'Opening fee refunded'],
])(
  'only confirms a rejected fee refund when its server marker is %s',
  async (refundedAt, expected) => {
    renderApplication({
      application: {
        id: 1,
        site_name: 'Rejected site',
        status: 'rejected',
        fee_quota: 94000000,
        fee_refunded_at: refundedAt,
        review_note: 'Please describe your service',
      },
    })
    expect(await screen.findByText(expected)).toBeVisible()
  }
)

it('blocks whitespace and overlong Unicode fields instead of dispatching an invalid request', async () => {
  const request = vi.spyOn(api, 'request')
  renderApplication()
  fireEvent.change(await screen.findByLabelText('Site name'), {
    target: { value: ' ' },
  })
  fireEvent.change(screen.getByLabelText('Application reason'), {
    target: { value: 'Valid reason' },
  })
  fireEvent.click(
    screen.getByRole('button', { name: /Pay .* and submit application/ })
  )
  expect(await screen.findByText('This field is required')).toBeVisible()
  expect(request).not.toHaveBeenCalled()
  fireEvent.change(screen.getByLabelText('Site name'), {
    target: { value: '🍁'.repeat(120) },
  })
  expect(screen.getByText('120/120')).toBeVisible()
  fireEvent.change(screen.getByLabelText('Application reason'), {
    target: { value: 'a'.repeat(1001) },
  })
  fireEvent.click(
    screen.getByRole('button', { name: /Pay .* and submit application/ })
  )
  expect(await screen.findByText('Value is too long')).toBeVisible()
  expect(request).not.toHaveBeenCalled()
})

it('keeps the application form and entered values after a rejected creation without retrying the charge', async () => {
  const request = vi.spyOn(api, 'request').mockResolvedValue({
    data: { success: false, message: 'Subsite changed. Reload before saving.' },
  })
  renderApplication()
  fireEvent.change(await screen.findByLabelText('Site name'), {
    target: { value: 'Retry manually' },
  })
  fireEvent.change(screen.getByLabelText('Application reason'), {
    target: { value: 'Team' },
  })
  fireEvent.click(
    screen.getByRole('button', { name: /Pay .* and submit application/ })
  )
  await waitFor(() => expect(request).toHaveBeenCalledTimes(1))
  expect(screen.getByLabelText('Site name')).toHaveValue('Retry manually')
  expect(
    within(screen.getByRole('form', { name: 'Subsite application' })).getByRole(
      'button'
    )
  ).toBeVisible()
})

it.each(Object.entries({ en, zhCN, zhTW, fr, ja, ru, vi: viLocale }))(
  'renders the qualification, form and fee action in %s and reacts to language changes',
  async (language, resources) => {
    i18next.addResourceBundle(
      language,
      'translation',
      resources.translation,
      true,
      true
    )
    renderApplication()
    await screen.findByLabelText('Site name')
    await act(async () => {
      await i18next.changeLanguage(language)
    })
    expect(
      screen.getByRole('heading', {
        name: resources.translation['Opening requirements and fees'],
      })
    ).toBeVisible()
    expect(
      screen.getByLabelText(resources.translation['Application reason'])
    ).toBeVisible()
    expect(
      screen.getByRole('button', {
        name: new RegExp(
          resources.translation['Pay {{fee}} and submit application'].replace(
            '{{fee}}',
            '.*'
          )
        ),
      })
    ).toBeVisible()
  }
)

it.each(Object.entries({ en, zhCN, zhTW, fr, ja, ru, vi: viLocale }))(
  'renders opening preparation and mail delivery in %s without publishing an unready address',
  async (language, resources) => {
    i18next.addResourceBundle(
      language,
      'translation',
      resources.translation,
      true,
      true
    )
    renderApplication({
      can_apply: false,
      block_reason: 'already_applied',
      application: {
        id: 1,
        site_name: 'Approved site',
        status: 'approved',
        fulfillment: {
          status: 'provisioning',
          domain: 's7.mapleai.dev',
          public_url: '',
          groups_initialized: true,
          group_count: 2,
          email_status: 'failed',
        },
      },
    })
    await screen.findByRole('heading', { name: 'Preparing your subsite' })
    await act(async () => {
      await i18next.changeLanguage(language)
    })
    expect(
      screen.getByRole('heading', {
        name: resources.translation['Preparing your subsite'],
      })
    ).toBeVisible()
    expect(
      screen.getByText(resources.translation['Opening email failed'])
    ).toBeVisible()
    expect(screen.queryByRole('link')).toBeNull()
  }
)
