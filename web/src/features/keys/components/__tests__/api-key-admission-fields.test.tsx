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
import { zodResolver } from '@hookform/resolvers/zod'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { useForm } from 'react-hook-form'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { afterEach, describe, expect, test, vi } from 'vitest'

import { Form } from '@/components/ui/form'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import {
  getApiKeyFormDefaultValues,
  getApiKeyFormSchema,
  transformFormDataToPayload,
  type ApiKeyFormValues,
} from '../../lib/api-key-form'
import type { ApiKeyFormData } from '../../types'
import { ApiKeyAdmissionFields } from '../api-key-admission-fields'

const i18n = createInstance()
await i18n.use(initReactI18next).init({
  lng: 'en',
  resources: { en: { translation: {} } },
})

function TestForm(props: { onSubmit: (data: ApiKeyFormData) => void }) {
  const form = useForm<ApiKeyFormValues>({
    resolver: zodResolver(getApiKeyFormSchema(i18n.t)),
    defaultValues: { ...getApiKeyFormDefaultValues(false), name: 'production' },
  })

  return (
    <Form {...form}>
      <form
        noValidate
        onSubmit={form.handleSubmit((data) =>
          props.onSubmit(transformFormDataToPayload(data))
        )}
      >
        <ApiKeyAdmissionFields form={form} />
        <button type='submit'>Save</button>
      </form>
    </Form>
  )
}

function renderForm(onSubmit = vi.fn<(data: ApiKeyFormData) => void>()) {
  render(
    <I18nextProvider i18n={i18n}>
      <TestForm onSubmit={onSubmit} />
    </I18nextProvider>
  )
  return onSubmit
}

afterEach(() => {
  useSystemConfigStore
    .getState()
    .setConfig({ currency: { ...DEFAULT_CURRENCY_CONFIG } })
})

describe('API key admission fields', () => {
  test('user can set request limits, rolling spending, and IP restrictions together', async () => {
    const submitted = renderForm()
    fireEvent.change(
      screen.getByRole('spinbutton', { name: 'Concurrent requests' }),
      { target: { value: '4' } }
    )
    fireEvent.change(
      screen.getByRole('spinbutton', { name: 'Queued requests' }),
      { target: { value: '8' } }
    )
    fireEvent.change(
      screen.getByRole('spinbutton', { name: 'Queue timeout (seconds)' }),
      { target: { value: '30' } }
    )
    fireEvent.change(
      screen.getByRole('spinbutton', { name: 'Requests per minute' }),
      { target: { value: '60' } }
    )
    fireEvent.change(
      screen.getByRole('spinbutton', { name: '5-hour spending limit (USD)' }),
      { target: { value: '1.25' } }
    )
    fireEvent.change(screen.getByRole('textbox', { name: 'IP blacklist' }), {
      target: { value: '192.0.2.1' },
    })
    const blockSwitch = screen.getByRole('switch', {
      name: 'Automatically block data center IPs',
    })
    await userEvent.click(blockSwitch)
    expect(blockSwitch).toHaveAttribute('aria-checked', 'true')
    await userEvent.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() =>
      expect(submitted).toHaveBeenCalledWith(
        expect.objectContaining({
          admission: {
            concurrency_limit: 4,
            queue_max_waiting: 8,
            queue_timeout_seconds: 30,
            requests_per_minute: 60,
            quota_5h: 625000,
            quota_1d: 0,
            quota_7d: 0,
            ip_blacklist: '192.0.2.1',
            auto_block_datacenter_ips: true,
          },
        })
      )
    )
  })

  test('clearing a numeric limit submits zero instead of an invalid numeric value', async () => {
    const submitted = renderForm()
    const limit = screen.getByRole('spinbutton', {
      name: 'Concurrent requests',
    })
    fireEvent.change(limit, { target: { value: '2' } })
    fireEvent.change(limit, { target: { value: '' } })
    await userEvent.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() =>
      expect(submitted).toHaveBeenCalledWith(
        expect.objectContaining({
          admission: expect.objectContaining({ concurrency_limit: 0 }),
        })
      )
    )
  })

  test('incomplete queue settings expose field errors and keep submission pending', async () => {
    const submitted = renderForm()
    fireEvent.change(
      screen.getByRole('spinbutton', { name: 'Queued requests' }),
      { target: { value: '1' } }
    )
    await userEvent.click(screen.getByRole('button', { name: 'Save' }))

    expect(
      await screen.findByText(
        'Set a concurrency limit before enabling the queue'
      )
    ).toBeVisible()
    expect(
      screen.getByRole('spinbutton', { name: 'Concurrent requests' })
    ).toHaveAttribute('aria-invalid', 'true')
    expect(
      screen.getByRole('spinbutton', { name: 'Queue timeout (seconds)' })
    ).toHaveAttribute('aria-invalid', 'true')
    expect(submitted).not.toHaveBeenCalled()
  })

  test('configured currency appears on every rolling spending input', () => {
    useSystemConfigStore.getState().setConfig({
      currency: {
        ...DEFAULT_CURRENCY_CONFIG,
        quotaDisplayType: 'CNY',
        usdExchangeRate: 7,
      },
    })
    renderForm()

    for (const window of ['5-hour', '24-hour', '7-day']) {
      expect(
        screen.getByRole('spinbutton', {
          name: `${window} spending limit (CNY)`,
        })
      ).toHaveValue(0)
    }
  })
})
