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
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { beforeEach, expect, it, vi } from 'vitest'

import en from '@/i18n/locales/en.json'
import zh from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'

import { BillingHistorySection } from '../components/billing-history-section'
import { OnlineTopupForm } from '../components/online-topup-form'

const i18n = createInstance()

it('offers retry for a failed history request and preserves confirmed rows on refresh failure', async () => {
  const request = vi
    .spyOn(api, 'get')
    .mockRejectedValueOnce(new Error('history unavailable'))
  render(
    <I18nextProvider i18n={i18n}>
      <BillingHistorySection />
    </I18nextProvider>
  )
  await screen.findByRole('alert')
  expect(
    screen.queryByText(i18n.t('No billing records found'))
  ).not.toBeInTheDocument()
  request.mockResolvedValueOnce({
    data: {
      success: true,
      data: {
        total: 1,
        items: [
          {
            id: 1,
            status: 'success',
            amount: 1,
            money: 1,
            trade_no: 'confirmed-order',
            payment_method: 'stripe',
            create_time: 1,
          },
        ],
      },
    },
  })
  fireEvent.click(screen.getByRole('button', { name: i18n.t('Retry') }))
  await screen.findByText('confirmed-order')
  expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  request.mockRejectedValueOnce(new Error('refresh unavailable'))
  fireEvent.click(screen.getByRole('button', { name: i18n.t('Refresh') }))
  await screen.findByRole('alert')
  expect(screen.getByText('confirmed-order')).toBeVisible()
  expect(
    screen.queryByText(i18n.t('No billing records found'))
  ).not.toBeInTheDocument()
  request.mockResolvedValueOnce({
    data: { success: true, data: { items: [], total: 0 } },
  })
  fireEvent.click(screen.getByRole('button', { name: i18n.t('Retry') }))
  await waitFor(() =>
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  )
  expect(screen.getByText(i18n.t('No billing records found'))).toBeVisible()
})

beforeEach(async () => {
  await i18n.use(initReactI18next).init({
    lng: 'zh',
    fallbackLng: false,
    nsSeparator: false,
    resources: { en, zh },
    interpolation: { escapeValue: false },
  })
})

it('translates billing history statuses and updates them when the language changes', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        total: 3,
        items: ['success', 'pending', 'expired'].map((status, id) => ({
          id,
          status,
          amount: 10,
          money: 10,
          trade_no: `order-${id}`,
          payment_method: 'stripe',
          create_time: 1,
        })),
      },
    },
  })
  render(
    <I18nextProvider i18n={i18n}>
      <BillingHistorySection />
    </I18nextProvider>
  )
  await screen.findByText('order-0')
  for (const label of ['成功', '待确认', '已过期']) {
    expect(screen.getByText(label)).toBeVisible()
  }
  await act(() => i18n.changeLanguage('en'))
  for (const label of ['Success', 'Pending', 'Expired']) {
    expect(screen.getByText(label)).toBeVisible()
  }
})

it.each([
  { priceRatio: 7.3, paid: '584', saved: '146', full: '146' },
  { priceRatio: 0.000123, paid: '0.0098', saved: '0.0025', full: '0.0025' },
])(
  'translates recharge presets and small custom entry without changing precision at price ratio $priceRatio',
  async ({ priceRatio, paid, saved, full }) => {
    render(
      <I18nextProvider i18n={i18n}>
        <OnlineTopupForm
          topupInfo={{
            enable_online_topup: true,
            enable_stripe_topup: false,
            pay_methods: [],
            min_topup: 1,
            stripe_min_topup: 1,
            amount_options: [100, 20],
            discount: {},
          }}
          presetAmounts={[{ value: 100, discount: 0.8 }, { value: 20 }]}
          selectedPreset={null}
          topupAmount={1}
          paymentAmount={priceRatio}
          priceRatio={priceRatio}
          calculating={false}
          paymentLoading={null}
          onSelectPreset={vi.fn()}
          onTopupAmountChange={vi.fn()}
          onPaymentMethodSelect={vi.fn()}
        />
      </I18nextProvider>
    )
    expect(screen.getByRole('button', { name: /^100 / })).toHaveTextContent(
      `优惠 20%支付 ${paid} • 节省 ${saved}`
    )
    expect(screen.getByRole('button', { name: /^20 / })).toHaveTextContent(
      `支付 ${full}`
    )
    expect(screen.getByRole('spinbutton')).toHaveAttribute('max', '10')
    await act(() => i18n.changeLanguage('en'))
    expect(screen.getByRole('button', { name: /^100 / })).toHaveTextContent(
      `20% OFFPay ${paid} • Save ${saved}`
    )
    expect(screen.getByRole('button', { name: /^20 / })).toHaveTextContent(
      `Pay ${full}`
    )
    expect(screen.getByRole('spinbutton')).toHaveAttribute('max', '10')
  }
)
