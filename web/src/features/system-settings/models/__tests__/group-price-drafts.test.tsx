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
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { afterEach, expect, it, vi } from 'vitest'

import { pricingOptions } from '@/features/model-pricing/pricing'
import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { SettingsPageProvider } from '../../components/settings-page-context'
import { ModelRatioForm } from '../model-ratio-form'
import { PriceChangeCard } from '../price-change-diff'
import { RatioSettingsCard } from '../ratio-settings-card'

const expression = 'tier("base", p * 1 + c * 2)'
const routeAExpression = 'tier("base", p * 3 + c * 6)'
const routeBExpression = 'tier("base", p * 4 + c * 8)'
type FormValues = Parameters<typeof ModelRatioForm>[0]['savedValues']
const saved: FormValues = {
  ModelPrice: '{}',
  ModelRatio: '{}',
  CacheRatio: '{}',
  CreateCacheRatio: '{}',
  CompletionRatio: '{}',
  ImageRatio: '{}',
  AudioRatio: '{}',
  AudioCompletionRatio: '{}',
  BillingMode: JSON.stringify({ shared: 'tiered_expr', other: 'tiered_expr' }),
  BillingExpr: JSON.stringify({ shared: expression, other: expression }),
  PluginBillingExpr: '{}',
  GroupBillingExpr: JSON.stringify({
    'route-a': { shared: routeAExpression, other: expression },
    'route-b': { shared: routeBExpression },
  }),
  ExposeRatioEnabled: false,
}

let client: QueryClient | undefined

afterEach(() => {
  cleanup()
  client?.clear()
  localStorage.clear()
  vi.restoreAllMocks()
  useAuthStore.getState().auth.reset()
})

function FormFixture(props: { onSave: (values: FormValues) => Promise<void> }) {
  const [actions, setActions] = useState<HTMLDivElement | null>(null)
  const form = useForm<FormValues>({ defaultValues: saved })
  return (
    <SettingsPageProvider
      actionsContainer={actions}
      titleStatusContainer={null}
    >
      <header>
        <div ref={setActions} />
      </header>
      <ModelRatioForm
        form={form}
        savedValues={saved}
        onSave={props.onSave}
        onReset={() => undefined}
        isSaving={false}
        isResetting={false}
      />
    </SettingsPageProvider>
  )
}

async function renderForm() {
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/option/model_pricing/issues') {
      return { data: { success: true, data: [] } }
    }
    return { data: { success: true, data: [], vendors: [] } }
  })
  const onSave = vi.fn(async (_values: FormValues) => undefined)
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={client}>
      <FormFixture onSave={onSave} />
    </QueryClientProvider>
  )
  await waitFor(() => expect(client?.isFetching()).toBe(0))
  return { onSave, user: userEvent.setup() }
}

async function deleteShared(user: ReturnType<typeof userEvent.setup>) {
  const row = screen.getByRole('row', { name: /shared/ })
  await user.click(within(row).getByRole('button', { name: 'Open menu' }))
  await user.click(await screen.findByRole('menuitem', { name: 'Delete' }))
}

it('shows the changed channel group and its old and new prices in the confirmation card', () => {
  render(
    <PriceChangeCard
      row={{
        name: 'shared',
        hasConflict: false,
        isDraftChanged: true,
        isDraftNew: false,
        isDraftDeleted: false,
        saved: {
          name: 'shared',
          hasConflict: false,
          groupBillingExpr: { 'route-a': routeAExpression },
        },
        draft: {
          name: 'shared',
          hasConflict: false,
          groupBillingExpr: { 'route-a': routeBExpression },
        },
      }}
      onUndo={() => undefined}
    />
  )
  const card = screen.getByRole('region', { name: 'Unsaved price changes' })
  expect(within(card).getAllByText('Channel group · route-a')).toHaveLength(2)
  expect(within(card).getByText('$3')).toBeVisible()
  expect(within(card).getByText('$4')).toBeVisible()
})

it('deletes one model from each channel group while preserving every other model in the saved form', async () => {
  const { onSave, user } = await renderForm()
  await deleteShared(user)
  await user.click(screen.getByRole('button', { name: /Save model prices/ }))
  const dialog = await screen.findByRole('alertdialog', {
    name: 'Confirm price changes',
  })
  await user.click(
    within(dialog).getByRole('button', { name: 'Confirm and save' })
  )
  await waitFor(() => expect(onSave).toHaveBeenCalledOnce())
  expect(JSON.parse(onSave.mock.calls[0][0].GroupBillingExpr ?? '{}')).toEqual({
    'route-a': { other: expression },
  })
})

it('undoes a deletion with all channel group expressions restored and no pending form changes', async () => {
  const { onSave, user } = await renderForm()
  await deleteShared(user)
  const row = screen.getByRole('row', { name: /shared/ })
  await user.click(within(row).getByRole('button', { name: 'Undo' }))
  expect(
    screen.getByRole('button', { name: /Save model prices/ })
  ).toBeDisabled()
  expect(onSave).not.toHaveBeenCalled()
  await deleteShared(user)
  await user.click(screen.getByRole('button', { name: /Save model prices/ }))
  const dialog = await screen.findByRole('alertdialog', {
    name: 'Confirm price changes',
  })
  expect(
    within(dialog).getAllByText('Channel group · route-a').length
  ).toBeGreaterThan(0)
  expect(
    within(dialog).getAllByText('Channel group · route-b').length
  ).toBeGreaterThan(0)
})

it('confirms and saves a group price edited from the table without changing other models or groups', async () => {
  const { onSave, user } = await renderForm()
  await user.click(screen.getByText('shared', { exact: true }))
  await user.click(
    await screen.findByRole('combobox', { name: 'Pricing scope' })
  )
  await user.click(await screen.findByRole('option', { name: 'route-a' }))
  const input = await screen.findByRole('textbox', { name: 'Input price' })
  expect(input).toHaveValue('3')
  await user.clear(input)
  await user.type(input, '5')
  const save = screen
    .getAllByRole('button', { name: /Save model prices/ })
    .find((button) => !button.closest('form'))
  if (!save) throw new Error('Page save action not found')
  expect(save).toBeEnabled()
  await user.click(save)
  const dialog = await screen.findByRole('alertdialog', {
    name: 'Confirm price changes',
  })
  expect(
    within(dialog).getAllByText('Channel group · route-a').length
  ).toBeGreaterThan(0)
  expect(within(dialog).getAllByText('$5').length).toBeGreaterThan(0)
  expect(onSave).not.toHaveBeenCalled()
  await user.click(
    within(dialog).getByRole('button', { name: 'Confirm and save' })
  )
  await waitFor(() => expect(onSave).toHaveBeenCalledOnce())
  expect(JSON.parse(onSave.mock.calls[0][0].GroupBillingExpr ?? '{}')).toEqual({
    'route-a': { shared: 'tier("base", p * 5 + c * 6)', other: expression },
    'route-b': { shared: routeBExpression },
  })
  expect(JSON.parse(onSave.mock.calls[0][0].BillingExpr)).toEqual({
    shared: expression,
    other: expression,
  })
})

it('submits the group override from the versioned pricing snapshot through the settings save API', async () => {
  useAuthStore.getState().auth.setUser({ id: 1, username: 'root', role: 100 })
  const configured = {
    'billing_setting.billing_mode': 'tiered_expr',
    'billing_setting.billing_expr': expression,
    'billing_setting.group_billing_expr': {
      'route-a': routeAExpression,
      'route-b': routeBExpression,
    },
  }
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/option/model_pricing') {
      return {
        data: {
          success: true,
          data: {
            options: pricingOptions(saved),
            empty_version: 'empty',
            entries: [
              {
                model_name: 'shared',
                version: 'snapshot-with-group-prices',
                configured,
                effective: configured,
              },
            ],
          },
        },
      }
    }
    return { data: { success: true, data: [], vendors: [] } }
  })
  const patch = vi.spyOn(api, 'patch').mockResolvedValue({
    data: { success: true },
  })
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={client}>
      <SettingsPageProvider actionsContainer={null} titleStatusContainer={null}>
        <RatioSettingsCard
          modelDefaults={{ ...saved, GroupBillingExpr: '{}' }}
          groupDefaults={{
            GroupRatio: '{}',
            TopupGroupRatio: '{}',
            UserUsableGroups: '{}',
            GroupGroupRatio: '{}',
            AutoGroups: '[]',
            MaxTokenAutoGroups: 5,
            DefaultUseAutoGroup: false,
            GroupSpecialUsableGroup: '{}',
          }}
          toolPricesDefault='{}'
          visibleTabs={['models']}
        />
      </SettingsPageProvider>
    </QueryClientProvider>
  )
  const user = userEvent.setup()
  await waitFor(() => expect(client?.isFetching()).toBe(0))
  const row = await screen.findByRole('row', { name: /shared/ })
  await user.click(within(row).getByRole('button', { name: 'Edit' }))
  await user.click(
    await screen.findByRole('combobox', { name: 'Pricing scope' })
  )
  await user.click(await screen.findByRole('option', { name: 'route-a' }))
  const input = await screen.findByRole('textbox', { name: 'Input price' })
  expect(input).toHaveValue('3')
  await user.clear(input)
  await user.type(input, '9')
  const save = screen
    .getAllByRole('button', { name: /Save model prices/ })
    .find((button) => !button.closest('form'))
  if (!save) throw new Error('Page save action not found')
  await user.click(save)
  const dialog = await screen.findByRole('alertdialog', {
    name: 'Confirm price changes',
  })
  await user.click(
    within(dialog).getByRole('button', { name: 'Confirm and save' })
  )
  await waitFor(() => expect(patch).toHaveBeenCalledOnce())
  expect(patch.mock.calls[0][1]).toMatchObject({
    changes: [
      {
        model_name: 'shared',
        expected_version: 'snapshot-with-group-prices',
        pricing: {
          'billing_setting.group_billing_expr': {
            'route-a': 'tier("base", p * 9 + c * 6)',
            'route-b': routeBExpression,
          },
        },
      },
    ],
  })
})
