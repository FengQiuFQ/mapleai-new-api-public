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
import {
  act,
  render,
  renderHook,
  screen,
  waitFor,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import type { VerificationOperation } from '@/features/auth/secure-verification/types'
import { useAuthStore } from '@/stores/auth-store'

import * as invoiceAPI from '../api'
import { InvoiceApplyForm } from '../invoice-apply-form'
import { InvoiceConfigForm } from '../invoice-config-form'
import { InvoiceDetail } from '../invoice-detail'
import { InvoiceIssuerConnection } from '../invoice-issuer-connection'
import { InvoiceWalletSection } from '../invoice-wallet-section'
import type {
  InvoiceConfig,
  InvoiceOptions,
  InvoiceRecord,
  InvoiceSource,
} from '../types'
import { useInvoiceOperation } from '../use-invoice-operation'

const verification = vi.hoisted(() => ({
  requestVerification: vi.fn(),
  cancel: vi.fn(),
}))
vi.mock(
  '@/features/auth/secure-verification/hooks/use-secure-verification',
  () => ({
    useSecureVerification: () => ({
      ...verification,
      dialogProps: {
        state: { phase: 'idle' },
        passkeyDomains: null,
        onCancel: verification.cancel,
        onRetry: vi.fn(),
        onInputChange: vi.fn(),
        onVerify: vi.fn(),
      },
    }),
  })
)
vi.mock('../api', () => ({
  INVOICE_QUERY_KEY: ['invoices'],
  getInvoiceOptions: vi.fn(),
  getInvoiceSources: vi.fn(),
  getInvoices: vi.fn(),
  getInvoice: vi.fn(),
  getInvoiceConfig: vi.fn(),
  getInvoiceUpstreamStatus: vi.fn(),
  previewInvoice: vi.fn(),
  submitInvoice: vi.fn(),
  syncInvoice: vi.fn(),
  downloadInvoice: vi.fn(),
  prepareInvoiceOperation: vi.fn(),
  performInvoiceOperation: vi.fn(),
}))

const options: InvoiceOptions = {
  enabled: true,
  default_item: 'Technical services',
  min_amount_cny: '0.01',
  surcharge_percent: '1',
  cny_to_balance_rate: '1',
  user_balance: 1000000,
  upstream_rates: { '6': '1' },
  tax_rates: { default_normal: ['6'], default_special: ['6'] },
  processing_days: '3–5',
}
const sources: InvoiceSource[] = [
  {
    id: 'topup:1',
    kind: 'topup',
    source_id: 1,
    reference: 'fiat-payment-1',
    amount_cny: '12.34',
    credited_quota: 10000,
    created_at: 1700000000,
    eligible: true,
    active_invoice_id: 0,
  },
  {
    id: 'redeem:2',
    kind: 'redeem',
    source_id: 2,
    reference: 'redeem-record-2',
    amount_cny: '0.10',
    credited_quota: 1000,
    created_at: 1700000000,
    eligible: true,
    active_invoice_id: 0,
  },
  {
    id: 'topup:3',
    kind: 'topup',
    source_id: 3,
    reference: 'already-invoiced',
    amount_cny: '1',
    credited_quota: 1000,
    created_at: 1700000000,
    eligible: false,
    active_invoice_id: 5,
    reason: 'This record already has an invoice',
  },
]
const invoice: InvoiceRecord = {
  id: 9,
  invoice_no: 'INV-FIXTURE',
  user_id: 1,
  version: 1,
  status: 'PENDING_REVIEW',
  invoice_amount_cny: '12.34',
  fee_amount_cny: '0.12',
  fee_quota: 1200,
  fee_refunded: false,
  buyer_name: 'Fixture buyer',
  category: 'normal',
  seller: 'default',
  tax_rate: '6',
  item_name: 'Technical services',
  downloadable: false,
  red_flush_status: 'NONE',
  created_at: 1700000000,
}
const config: InvoiceConfig = {
  enabled: false,
  api_base_url: 'https://issuer.example',
  api_key_configured: true,
  webhook_secret_configured: true,
  surcharge_percent: '1',
  cny_to_balance_rate: '1',
  default_item: 'Technical services',
  min_amount_cny: '0.01',
  version: 2,
}
const prepared = {
  scope: 'invoice.manage' as const,
  context: {
    action: 'configure',
    invoice_id: 0,
    version: 2,
    digest: 'a'.repeat(64),
  },
} satisfies VerificationOperation

function wrap() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  return {
    client,
    wrapper: ({ children }: { children: React.ReactNode }) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    ),
  }
}

beforeEach(() => {
  verification.requestVerification.mockResolvedValue({
    proof_token: 'fixture-proof',
  })
  vi.mocked(invoiceAPI.prepareInvoiceOperation).mockResolvedValue(prepared)
  vi.mocked(invoiceAPI.getInvoiceOptions).mockResolvedValue(options)
  vi.mocked(invoiceAPI.getInvoiceSources).mockResolvedValue({
    items: sources,
    next_topup: -1,
    next_redeem: -1,
  })
  vi.mocked(invoiceAPI.getInvoices).mockResolvedValue([])
  vi.mocked(invoiceAPI.getInvoice).mockResolvedValue(invoice)
  vi.mocked(invoiceAPI.previewInvoice).mockResolvedValue({
    invoice_amount_cny: '12.34',
    fee_amount_cny: '0.12',
    fee_quota: 1200,
    remaining_quota: 998800,
    sufficient_balance: true,
    source_ids: ['topup:1'],
  })
})
afterEach(() => {
  vi.resetAllMocks()
  useAuthStore.getState().auth.reset()
})

describe('invoice application', () => {
  it('loads older funding sources without discarding the selection or preview after a page failure', async () => {
    vi.mocked(invoiceAPI.getInvoiceSources)
      .mockResolvedValueOnce({
        items: sources.slice(0, 1),
        next_topup: 1,
        next_redeem: 0,
      })
      .mockRejectedValueOnce(new Error('Older page unavailable'))
      .mockResolvedValueOnce({
        items: sources.slice(1, 2),
        next_topup: -1,
        next_redeem: -1,
      })
    const user = userEvent.setup()
    render(<InvoiceWalletSection />, { wrapper: wrap().wrapper })
    await user.click(
      await screen.findByRole('checkbox', { name: /fiat-payment-1/ })
    )
    await user.click(
      screen.getByRole('button', { name: 'Preview invoice fees' })
    )
    expect(await screen.findByText('0.12 CNY')).toBeVisible()
    await user.click(
      screen.getByRole('button', { name: 'Load older invoice sources' })
    )
    expect(
      await screen.findByText(
        'Failed to load older invoice sources. Retry to continue.'
      )
    ).toBeVisible()
    expect(
      screen.getByRole('checkbox', { name: /fiat-payment-1/ })
    ).toBeChecked()
    expect(screen.getByText('0.12 CNY')).toBeVisible()
    await user.click(
      screen.getByRole('button', { name: 'Load older invoice sources' })
    )
    expect(
      await screen.findByRole('checkbox', { name: /redeem-record-2/ })
    ).toBeVisible()
    expect(
      screen.getByRole('checkbox', { name: /fiat-payment-1/ })
    ).toBeChecked()
    expect(invoiceAPI.getInvoiceSources).toHaveBeenLastCalledWith(
      expect.any(AbortSignal),
      1,
      0
    )
  })

  it('hides disabled entry without making a private source request, while keeping existing history', async () => {
    vi.mocked(invoiceAPI.getInvoiceOptions).mockResolvedValue({
      ...options,
      enabled: false,
    })
    const { wrapper } = wrap()
    const view = render(<InvoiceWalletSection />, { wrapper })
    await waitFor(() => expect(invoiceAPI.getInvoices).toHaveBeenCalled())
    expect(
      screen.queryByRole('heading', { name: 'Invoices' })
    ).not.toBeInTheDocument()
    expect(invoiceAPI.getInvoiceSources).not.toHaveBeenCalled()
    view.unmount()
    vi.mocked(invoiceAPI.getInvoices).mockResolvedValue([invoice])
    render(<InvoiceWalletSection />, { wrapper: wrap().wrapper })
    expect(
      await screen.findByRole('table', { name: 'Invoice history' })
    ).toBeVisible()
    expect(
      screen.queryByRole('button', { name: 'Submit invoice application' })
    ).not.toBeInTheDocument()
  })

  it('selects authoritative sources, preserves exact fee strings and invalidates an outdated preview', async () => {
    const user = userEvent.setup()
    render(
      <InvoiceApplyForm
        options={options}
        sources={sources}
        onSubmitted={vi.fn()}
      />
    )
    expect(
      screen.getByRole('checkbox', { name: /already-invoiced/ })
    ).toHaveAttribute('aria-disabled', 'true')
    await user.click(screen.getByRole('checkbox', { name: /fiat-payment-1/ }))
    await user.click(
      screen.getByRole('button', { name: 'Preview invoice fees' })
    )
    expect(await screen.findByText('0.12 CNY')).toBeVisible()
    expect(invoiceAPI.previewInvoice).toHaveBeenCalledWith(
      {
        source_ids: ['topup:1'],
        category: 'normal',
        seller: 'default',
        tax_rate: '6',
      },
      expect.any(AbortSignal)
    )
    expect(
      screen.getByRole('button', { name: 'Submit invoice application' })
    ).toBeEnabled()
    await user.click(screen.getByRole('checkbox', { name: /redeem-record-2/ }))
    expect(screen.queryByText('0.12 CNY')).not.toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Submit invoice application' })
    ).toBeDisabled()
  })

  it('retains the same application idempotency key after a lost response', async () => {
    const user = userEvent.setup()
    const submitted = vi.fn()
    vi.mocked(invoiceAPI.submitInvoice)
      .mockRejectedValueOnce(new Error('Lost response'))
      .mockResolvedValueOnce({ invoice, idempotent_replay: true })
    render(
      <InvoiceApplyForm
        options={options}
        sources={sources}
        onSubmitted={submitted}
      />
    )
    await user.click(screen.getByRole('checkbox', { name: /fiat-payment-1/ }))
    await user.click(
      screen.getByRole('button', { name: 'Preview invoice fees' })
    )
    await screen.findByText('0.12 CNY')
    await user.type(screen.getByLabelText('Invoice purchaser'), 'Fixture buyer')
    await user.click(
      screen.getByRole('button', { name: 'Submit invoice application' })
    )
    await waitFor(() =>
      expect(
        screen.getByRole('button', { name: 'Submit invoice application' })
      ).toBeEnabled()
    )
    await user.click(
      screen.getByRole('button', { name: 'Submit invoice application' })
    )
    await waitFor(() => expect(submitted).toHaveBeenCalledWith(invoice.id))
    expect(invoiceAPI.submitInvoice).toHaveBeenCalledTimes(2)
    expect(vi.mocked(invoiceAPI.submitInvoice).mock.calls[0]?.[0]).toEqual(
      vi.mocked(invoiceAPI.submitInvoice).mock.calls[1]?.[0]
    )
  })

  it('blocks an invoice fee when the authoritative preview reports insufficient funds', async () => {
    const user = userEvent.setup()
    vi.mocked(invoiceAPI.previewInvoice).mockResolvedValue({
      invoice_amount_cny: '12.34',
      fee_amount_cny: '0.12',
      fee_quota: 1200,
      remaining_quota: -1200,
      sufficient_balance: false,
      source_ids: ['topup:1'],
    })
    render(
      <InvoiceApplyForm
        options={options}
        sources={sources}
        onSubmitted={vi.fn()}
      />
    )
    await user.click(screen.getByRole('checkbox', { name: /fiat-payment-1/ }))
    await user.click(
      screen.getByRole('button', { name: 'Preview invoice fees' })
    )
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Insufficient wallet balance for the invoice fee'
    )
    expect(
      screen.getByRole('button', { name: 'Submit invoice application' })
    ).toBeDisabled()
    expect(invoiceAPI.submitInvoice).not.toHaveBeenCalled()
  })

  it('shows an uncertain issuer outcome without another approval or download', async () => {
    vi.mocked(invoiceAPI.getInvoice).mockResolvedValue({
      ...invoice,
      status: 'UNKNOWN',
    })
    render(<InvoiceDetail id={invoice.id} admin onClose={vi.fn()} />, {
      wrapper: wrap().wrapper,
    })
    expect(
      await screen.findByText('Invoice reconciliation required')
    ).toBeVisible()
    expect(
      screen.getByText(
        'The invoice issuer may have received this request. Synchronize its status before taking another action.'
      )
    ).toBeVisible()
    expect(
      screen.queryByRole('button', { name: 'Approve invoice' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Download invoice PDF' })
    ).not.toBeInTheDocument()
  })

  it('shows red-flushed invoices and their original review details without downloads', async () => {
    vi.mocked(invoiceAPI.getInvoice).mockResolvedValue({
      ...invoice,
      status: 'COMPLETED',
      downloadable: true,
      red_flush_status: 'COMPLETED',
      fee_refunded: true,
      tax_rate: '6%',
      specification: 'Fixture specification',
      unit: 'Service',
      remark: 'Fixture remark',
    })
    render(<InvoiceDetail id={invoice.id} onClose={vi.fn()} />, {
      wrapper: wrap().wrapper,
    })
    expect(await screen.findByText('Invoice red-flushed')).toBeVisible()
    expect(screen.getByText('6%')).toBeVisible()
    expect(screen.getByText('Fixture specification')).toBeVisible()
    expect(screen.getByText('Fixture remark')).toBeVisible()
    expect(screen.getByText('(Refunded)')).toBeVisible()
    expect(
      screen.queryByRole('button', { name: 'Download invoice PDF' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Download original invoice' })
    ).not.toBeInTheDocument()
  })
})

describe('invoice administrative verification', () => {
  it('keeps issuer credentials out of query and mutation caches and clears them after save', async () => {
    const user = userEvent.setup()
    vi.mocked(invoiceAPI.performInvoiceOperation).mockResolvedValue(config)
    const { client, wrapper } = wrap()
    render(<InvoiceConfigForm config={config} />, { wrapper })
    await user.type(
      screen.getByLabelText('Invoice issuer API key'),
      'fixture-private-key'
    )
    await user.type(
      screen.getByLabelText('Invoice webhook secret'),
      'fixture-private-webhook'
    )
    await user.click(
      screen.getByRole('button', { name: 'Save invoice configuration' })
    )
    await waitFor(() =>
      expect(invoiceAPI.performInvoiceOperation).toHaveBeenCalledTimes(1)
    )
    const preparedBody = vi.mocked(invoiceAPI.prepareInvoiceOperation).mock
      .calls[0]?.[2]
    const savedBody = vi.mocked(invoiceAPI.performInvoiceOperation).mock
      .calls[0]?.[2]
    expect(preparedBody).toBe(savedBody)
    if (typeof savedBody !== 'string') throw new Error('Missing save body')
    expect(JSON.parse(savedBody)).toMatchObject({
      api_key: 'fixture-private-key',
      webhook_secret: 'fixture-private-webhook',
      configuration: { version: 2 },
    })
    await waitFor(() =>
      expect(screen.getByLabelText('Invoice issuer API key')).toHaveValue('')
    )
    expect(screen.getByLabelText('Invoice webhook secret')).toHaveValue('')
    expect(client.getMutationCache().getAll()).toEqual([])
    expect(JSON.stringify(client.getQueryCache().getAll())).not.toContain(
      'fixture-private'
    )
  })

  it('does not save after verification is cancelled', async () => {
    verification.requestVerification.mockResolvedValue(null)
    const { result } = renderHook(() => useInvoiceOperation())
    await act(async () => {
      expect(
        await result.current.run('configure', 0, { api_key: 'private' })
      ).toBeNull()
    })
    expect(invoiceAPI.performInvoiceOperation).not.toHaveBeenCalled()
  })

  it('requires explicit confirmation before requesting an issuer callback test', async () => {
    useAuthStore
      .getState()
      .auth.setUser({ id: 1, username: 'fixture-root', role: 100 })
    vi.mocked(invoiceAPI.getInvoiceUpstreamStatus).mockResolvedValue({
      configured: true,
      connected: true,
      balance: '123.45',
      currency: 'CNY',
      rates: { EXEMPT: '3', '6%': '10' },
      webhook_url: 'https://mapleai.example/api/invoice/webhook',
      webhook_enabled: true,
    })
    vi.mocked(invoiceAPI.performInvoiceOperation).mockResolvedValue({})
    const user = userEvent.setup()
    render(<InvoiceIssuerConnection config={config} />, {
      wrapper: wrap().wrapper,
    })
    expect(await screen.findByText('Invoice issuer connected')).toBeVisible()
    expect(screen.getByText('123.45 CNY')).toBeVisible()
    expect(screen.getByText('6%')).toBeVisible()
    await user.click(
      screen.getByRole('button', { name: 'Test invoice callback' })
    )
    expect(invoiceAPI.prepareInvoiceOperation).not.toHaveBeenCalled()
    await user.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(invoiceAPI.performInvoiceOperation).not.toHaveBeenCalled()
    await user.click(
      screen.getByRole('button', { name: 'Test invoice callback' })
    )
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    await waitFor(() =>
      expect(invoiceAPI.performInvoiceOperation).toHaveBeenCalledTimes(1)
    )
    expect(invoiceAPI.prepareInvoiceOperation).toHaveBeenCalledWith(
      'webhook_test',
      0,
      '{"version":2}',
      expect.any(AbortSignal)
    )
    expect(invoiceAPI.performInvoiceOperation).toHaveBeenCalledWith(
      'webhook_test',
      0,
      '{"version":2}',
      'fixture-proof',
      expect.any(AbortSignal)
    )
  })

  it('binds callback configuration to the reviewed version without exposing any issuer secret', async () => {
    useAuthStore
      .getState()
      .auth.setUser({ id: 1, username: 'fixture-root', role: 100 })
    vi.mocked(invoiceAPI.getInvoiceUpstreamStatus).mockResolvedValue({
      configured: true,
      connected: true,
      webhook_url: 'https://mapleai.example/api/invoice/webhook',
      webhook_enabled: true,
    })
    vi.mocked(invoiceAPI.performInvoiceOperation).mockResolvedValue({})
    const user = userEvent.setup()
    const { client, wrapper } = wrap()
    render(<InvoiceIssuerConnection config={config} />, { wrapper })
    await screen.findByText('Invoice issuer connected')
    const input = screen.getByLabelText('Invoice callback URL')
    await user.clear(input)
    await user.type(input, 'https://other.example/api/invoice/webhook')
    await user.click(
      screen.getByRole('button', {
        name: 'Save invoice callback configuration',
      })
    )
    await waitFor(() =>
      expect(invoiceAPI.performInvoiceOperation).toHaveBeenCalledTimes(1)
    )
    const body =
      '{"version":2,"url":"https://other.example/api/invoice/webhook","enabled":true}'
    expect(invoiceAPI.prepareInvoiceOperation).toHaveBeenCalledWith(
      'webhook_save',
      0,
      body,
      expect.any(AbortSignal)
    )
    expect(invoiceAPI.performInvoiceOperation).toHaveBeenCalledWith(
      'webhook_save',
      0,
      body,
      'fixture-proof',
      expect.any(AbortSignal)
    )
    expect(
      screen.queryByLabelText('Invoice webhook secret')
    ).not.toBeInTheDocument()
    expect(client.getMutationCache().getAll()).toEqual([])
  })

  it.each(['account', 'role', 'subsite'] as const)(
    'drops an invoice operation result after the %s changes',
    async (kind) => {
      useAuthStore
        .getState()
        .auth.setUser({ id: 1, username: 'first', role: 100 })
      let resolve!: (value: InvoiceConfig) => void
      vi.mocked(invoiceAPI.performInvoiceOperation).mockImplementation(
        () =>
          new Promise((done) => {
            resolve = done
          })
      )
      const { result } = renderHook(() => useInvoiceOperation())
      let pending!: Promise<unknown>
      act(() => {
        pending = result.current.run('configure', 0, {
          api_key: 'fixture-private',
        })
      })
      await waitFor(() =>
        expect(invoiceAPI.performInvoiceOperation).toHaveBeenCalled()
      )
      act(() =>
        useAuthStore
          .getState()
          .auth.setUser({
            id: kind === 'account' ? 2 : 1,
            username: 'another-user',
            role: kind === 'role' ? 10 : 100,
            subsite_id: kind === 'subsite' ? 7 : 0,
          })
      )
      await act(async () => {
        resolve(config)
        expect(await pending).toBeNull()
      })
      expect(
        vi.mocked(invoiceAPI.performInvoiceOperation).mock.calls[0]?.[4].aborted
      ).toBe(true)
    }
  )

  it('discards a late preparation after unmount before opening verification', async () => {
    let resolve!: (operation: typeof prepared) => void
    vi.mocked(invoiceAPI.prepareInvoiceOperation).mockImplementation(
      () =>
        new Promise((done) => {
          resolve = done
        })
    )
    const { result, unmount } = renderHook(() => useInvoiceOperation())
    let pending!: Promise<unknown>
    act(() => {
      pending = result.current.run('approve', invoice.id, { version: 1 })
    })
    unmount()
    await act(async () => {
      resolve(prepared)
      await pending
    })
    expect(verification.requestVerification).not.toHaveBeenCalled()
    expect(invoiceAPI.performInvoiceOperation).not.toHaveBeenCalled()
    expect(
      vi.mocked(invoiceAPI.prepareInvoiceOperation).mock.calls[0]?.[3].aborted
    ).toBe(true)
  })
})
