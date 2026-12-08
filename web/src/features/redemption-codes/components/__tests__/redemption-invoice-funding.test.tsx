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
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'
import {
  useSystemConfigStore,
  DEFAULT_CURRENCY_CONFIG,
} from '@/stores/system-config-store'

import type { Redemption } from '../../types'
import { RedemptionsMutateDrawer } from '../redemptions-mutate-drawer'
import { RedemptionsProvider } from '../redemptions-provider'

vi.mock('../redemptions-export-dialog', () => ({
  RedemptionsExportDialog: () => null,
}))

function tree(open = true, currentRow?: Redemption) {
  return (
    <RedemptionsProvider>
      <RedemptionsMutateDrawer
        open={open}
        onOpenChange={vi.fn()}
        currentRow={currentRow}
      />
    </RedemptionsProvider>
  )
}

beforeEach(() => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'fixture-admin', role: 100 })
  useSystemConfigStore
    .getState()
    .setConfig({ currency: { ...DEFAULT_CURRENCY_CONFIG } })
})

afterEach(() => {
  vi.restoreAllMocks()
  sessionStorage.clear()
  localStorage.clear()
  useAuthStore.getState().auth.reset()
})

describe('redemption funding configuration', () => {
  it('submits a canonical per-code cash amount and restores only creation draft fields', async () => {
    const post = vi
      .spyOn(api, 'post')
      .mockResolvedValue({ data: { success: true, data: [] } })
    const user = userEvent.setup()
    const view = render(tree())
    await user.type(screen.getByLabelText('Name'), 'Paid fixture')
    await user.type(
      screen.getByLabelText('Funding reference'),
      'cash-receipt-1'
    )
    await user.type(
      screen.getByLabelText('Actual invoice amount per code (CNY)'),
      '12.3'
    )
    view.rerender(tree(false))
    expect(
      sessionStorage.getItem('maple:dialog-draft:v1:1:0::redemption:create')
    ).toContain('cash-receipt-1')
    view.rerender(tree())
    await waitFor(() =>
      expect(screen.getByLabelText('Funding reference')).toHaveValue(
        'cash-receipt-1'
      )
    )
    expect(
      screen.getByLabelText('Actual invoice amount per code (CNY)')
    ).toHaveValue('12.3')
    await user.click(screen.getByRole('button', { name: 'Save changes' }))
    await waitFor(() => expect(post).toHaveBeenCalledTimes(1))
    expect(post).toHaveBeenCalledWith(
      '/api/redemption/',
      expect.objectContaining({
        invoice_source_type: 'balance',
        invoice_source_ref: 'cash-receipt-1',
        invoice_amount_cny: '12.30',
      })
    )
    expect(
      sessionStorage.getItem('maple:dialog-draft:v1:1:0::redemption:create')
    ).toBeNull()
  })

  it('clears a cash amount when selecting non-cash administrator credit', async () => {
    const post = vi
      .spyOn(api, 'post')
      .mockResolvedValue({ data: { success: true, data: [] } })
    const user = userEvent.setup()
    render(tree())
    await user.type(screen.getByLabelText('Name'), 'Gift fixture')
    await user.type(
      screen.getByLabelText('Actual invoice amount per code (CNY)'),
      '100.00'
    )
    await user.click(screen.getByRole('combobox', { name: 'Funding source' }))
    await user.click(
      await screen.findByRole('option', {
        name: 'Administrator credit (not invoice eligible)',
      })
    )
    expect(
      screen.getByLabelText('Actual invoice amount per code (CNY)')
    ).toBeDisabled()
    expect(
      screen.getByLabelText('Actual invoice amount per code (CNY)')
    ).toHaveValue('')
    await user.click(screen.getByRole('button', { name: 'Save changes' }))
    await waitFor(() => expect(post).toHaveBeenCalledTimes(1))
    expect(post).toHaveBeenCalledWith(
      '/api/redemption/',
      expect.objectContaining({
        invoice_source_type: 'admin_balance',
        invoice_amount_cny: '',
      })
    )
  })

  it('keeps immutable source facts read-only and out of update requests', async () => {
    const original: Redemption = {
      id: 17,
      user_id: 1,
      name: 'Stored fixture',
      key: '',
      status: 1,
      quota: 500001,
      created_time: 1,
      redeemed_time: 0,
      expired_time: 0,
      used_user_id: 0,
      invoice_source_type: 'balance',
      invoice_source_ref: 'original-payment',
      invoice_amount_cny: '19.99',
    }
    vi.spyOn(api, 'get').mockResolvedValue({
      data: { success: true, data: original },
    })
    const put = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true, data: original } })
    const user = userEvent.setup()
    render(tree(true, original))
    expect(await screen.findByText('original-payment')).toBeVisible()
    expect(screen.getByText('19.99 CNY')).toBeVisible()
    expect(
      screen.queryByRole('combobox', { name: 'Funding source' })
    ).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Funding reference')).not.toBeInTheDocument()
    await user.clear(screen.getByLabelText('Name'))
    await user.type(screen.getByLabelText('Name'), 'Renamed fixture')
    await user.click(screen.getByRole('button', { name: 'Save changes' }))
    await waitFor(() => expect(put).toHaveBeenCalledTimes(1))
    const payload: unknown = put.mock.calls[0]?.[1]
    expect(payload).toMatchObject({
      id: 17,
      name: 'Renamed fixture',
      quota: 500001,
    })
    expect(payload).not.toHaveProperty('invoice_source_type')
    expect(payload).not.toHaveProperty('invoice_source_ref')
    expect(payload).not.toHaveProperty('invoice_amount_cny')
  })

  it('blocks invalid cash amounts before any create request', async () => {
    const post = vi
      .spyOn(api, 'post')
      .mockResolvedValue({ data: { success: true, data: [] } })
    const user = userEvent.setup()
    render(tree())
    await user.type(screen.getByLabelText('Name'), 'Invalid fixture')
    await user.type(
      screen.getByLabelText('Actual invoice amount per code (CNY)'),
      '1.234'
    )
    await user.click(screen.getByRole('button', { name: 'Save changes' }))
    expect(
      await screen.findByText(
        'Enter a positive CNY amount up to 1000000000 with at most two decimal places'
      )
    ).toBeVisible()
    expect(post).not.toHaveBeenCalled()
  })

  it('does not describe a non-cash historical code as using an invoice conversion rate', async () => {
    const original: Redemption = {
      id: 18,
      user_id: 1,
      name: 'Gift fixture',
      key: '',
      status: 1,
      quota: 500000,
      created_time: 1,
      redeemed_time: 0,
      expired_time: 0,
      used_user_id: 0,
      invoice_source_type: 'admin_balance',
      invoice_source_ref: 'non-cash-gift',
      invoice_amount_cny: '',
    }
    vi.spyOn(api, 'get').mockResolvedValue({
      data: { success: true, data: original },
    })
    render(tree(true, original))
    expect(await screen.findByText('Not invoice eligible')).toBeVisible()
    expect(
      screen.queryByText('Use configured conversion rate')
    ).not.toBeInTheDocument()
  })
})
