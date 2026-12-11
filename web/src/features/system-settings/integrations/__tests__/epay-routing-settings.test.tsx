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
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { SettingsPageProvider } from '../../components/settings-page-context'
import { EpayRoutingSettings } from '../epay-routing-settings'

const routing = {
  mode: 'split',
  secondary_weight: 50,
  secondary_methods: ['alipay', 'wxpay'],
  custom_amount_enabled: true,
  custom_amount_min: 1,
  custom_amount_max: 120,
  custom_route_threshold: 10,
  custom_route_gateway: 'secondary',
  method_routes: {},
}
const settings = {
  'payment_setting.epay_routing': JSON.stringify(routing),
  'payment_setting.epay_secondary_address': 'https://secondary.example',
  'payment_setting.epay_secondary_id': 'fixture-merchant',
  'payment_setting.epay_secondary_private_key': '',
  'payment_setting.epay_secondary_public_key': 'fixture-public-key',
}

function Fixture() {
  const [actions, setActions] = useState<HTMLDivElement | null>(null)
  return (
    <SettingsPageProvider actionsContainer={actions}>
      <div ref={setActions} />
      <EpayRoutingSettings settings={settings} />
    </SettingsPageProvider>
  )
}

afterEach(() => vi.restoreAllMocks())

describe('payment routing administration', () => {
  it('saves independent USDT and large Alipay routes while keeping WeChat on normal routing', async () => {
    const put = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const actor = userEvent.setup()
    render(
      <QueryClientProvider client={new QueryClient()}>
        <Fixture />
      </QueryClientProvider>
    )
    await actor.click(screen.getByRole('combobox', { name: 'USDT gateway' }))
    await actor.click(
      screen.getByRole('option', { name: 'Primary gateway only' })
    )
    await actor.click(
      screen.getByRole('combobox', { name: 'Alipay large payment gateway' })
    )
    await actor.click(screen.getByRole('option', { name: 'Primary gateway' }))
    await actor.clear(
      screen.getByLabelText('Alipay large payment threshold (CNY)')
    )
    await actor.type(
      screen.getByLabelText('Alipay large payment threshold (CNY)'),
      '10'
    )
    expect(
      screen.getByRole('combobox', { name: 'WeChat Pay gateway' })
    ).toHaveTextContent('Follow normal routing')
    await actor.click(screen.getByRole('button', { name: 'Save Changes' }))
    await waitFor(() => expect(put).toHaveBeenCalledTimes(1))
    const saved = put.mock.calls[0][1] as { key: string; value: string }
    expect(JSON.parse(saved.value).method_routes).toEqual({
      usdt: {
        mode: 'primary',
        large_amount_threshold: 0,
        large_amount_gateway: '',
      },
      alipay: {
        mode: '',
        large_amount_threshold: 10,
        large_amount_gateway: 'primary',
      },
    })
  })

  it('switches to one gateway and saves a custom cap without clearing the private key', async () => {
    const put = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const actor = userEvent.setup()
    render(
      <QueryClientProvider client={new QueryClient()}>
        <Fixture />
      </QueryClientProvider>
    )
    expect(
      screen.getByRole('combobox', { name: 'Payment routing' })
    ).toHaveTextContent('Split between gateways')
    expect(
      screen.getByRole('combobox', { name: 'Custom amount gateway' })
    ).toHaveTextContent('Secondary gateway')
    expect(screen.getByLabelText('Secondary gateway share (%)')).toHaveValue(50)
    await actor.click(screen.getByRole('combobox', { name: 'Payment routing' }))
    await actor.click(
      screen.getByRole('option', { name: 'Primary gateway only' })
    )
    expect(
      screen.getByRole('combobox', { name: 'Payment routing' })
    ).toHaveTextContent('Primary gateway only')
    expect(
      screen.queryByLabelText('Secondary gateway share (%)')
    ).not.toBeInTheDocument()
    await actor.clear(screen.getByLabelText('Custom amount maximum'))
    await actor.type(screen.getByLabelText('Custom amount maximum'), '10')
    await actor.click(screen.getByRole('button', { name: 'Save Changes' }))
    await waitFor(() => expect(put).toHaveBeenCalled())
    const payload = put.mock.calls.map(([, body]) => body)
    expect(payload).toEqual([
      {
        key: 'payment_setting.epay_routing',
        value: JSON.stringify({
          ...routing,
          mode: 'primary',
          custom_amount_max: 10,
        }),
      },
    ])
  })

  it('turns custom entry off without changing payment presets', async () => {
    const put = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const actor = userEvent.setup()
    render(
      <QueryClientProvider client={new QueryClient()}>
        <Fixture />
      </QueryClientProvider>
    )
    await actor.click(
      screen.getByRole('switch', { name: 'Custom top-up amounts' })
    )
    expect(
      screen.queryByLabelText('Custom amount maximum')
    ).not.toBeInTheDocument()
    await actor.click(screen.getByRole('button', { name: 'Save Changes' }))
    await waitFor(() => expect(put).toHaveBeenCalledTimes(1))
    expect(put.mock.calls[0][1]).toEqual({
      key: 'payment_setting.epay_routing',
      value: JSON.stringify({ ...routing, custom_amount_enabled: false }),
    })
  })
})
