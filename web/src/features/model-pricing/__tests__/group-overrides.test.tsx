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
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'
import { usePricingPreferencesStore } from '@/stores/pricing-preferences-store'

import { ModelPricingPanel } from '../model-pricing-panel'

const globalExpression = 'tier("base", p * 1 + c * 2 + cr * 0.1)'
const groupExpressions = {
  'route-a': 'tier("base", p * 3 + c * 6 + cr * 0.3)',
  'route-b':
    '(hour("Asia/Shanghai") >= 8 ? 1 : 0.5) * (len <= 200000 ? tier("short", p * 4 + c * 8 + cr * 0.4) : tier("long", p * 8 + c * 16 + cr * 0.8))',
}
const clients: QueryClient[] = []

afterEach(() => {
  cleanup()
  for (const client of clients) client.clear()
  clients.length = 0
  useAuthStore.getState().auth.setUser(null)
})

function renderPricing(failSave = false, groupLabel = '') {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'administrator', role: 100 })
  usePricingPreferencesStore.setState({ currency: 'USD' })
  const values = {
    'billing_setting.billing_mode': 'tiered_expr',
    'billing_setting.billing_expr': globalExpression,
    'billing_setting.group_billing_expr': groupExpressions,
  }
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    let data: unknown = []
    if (url === '/api/option/model_pricing') {
      data = {
        entries: [
          {
            model_name: 'shared-model',
            version: 'v1',
            configured: values,
            effective: values,
          },
        ],
      }
    } else if (url === '/api/user/self/groups' && groupLabel) {
      data = {
        'route-a': {
          label: groupLabel,
          platform: 'openai',
          ratio: 1,
          desc: '',
        },
      }
    }
    return {
      data: {
        success: true,
        data,
        vendors: [],
        group_ratio: { 'route-a': 1, 'route-b': 2, 'route-c': 1 },
      },
    }
  })
  const save = vi.spyOn(api, 'patch').mockImplementation(async () => ({
    data: {
      success: !failSave,
      message: failSave ? 'Pricing save failed' : '',
    },
  }))
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  })
  clients.push(client)
  render(
    <QueryClientProvider client={client}>
      <ModelPricingPanel modelName='shared-model' />
    </QueryClientProvider>
  )
  return { user: userEvent.setup(), save }
}

async function selectScope(
  user: ReturnType<typeof userEvent.setup>,
  scope: string
) {
  await user.click(
    await screen.findByRole('combobox', { name: 'Pricing scope' })
  )
  await user.click(await screen.findByRole('option', { name: scope }))
}

it('loads the selected group expression for the same model and retains its unsaved draft when switching back', async () => {
  const { user } = renderPricing()
  await selectScope(user, 'route-a')
  const input = await screen.findByRole('textbox', { name: 'Input price' })
  expect(input).toHaveValue('3')
  await user.clear(input)
  await user.type(input, '5')
  await selectScope(user, 'route-b')
  if (!screen.queryByRole('textbox', { name: 'Billing expression' })) {
    await user.click(screen.getByRole('combobox', { name: 'Editor mode' }))
    await user.click(screen.getByRole('option', { name: 'Expression editor' }))
  }
  expect(
    screen.getByRole('textbox', { name: 'Billing expression' })
  ).toHaveValue(groupExpressions['route-b'])
  await selectScope(user, 'route-a')
  expect(
    await screen.findByRole('textbox', { name: 'Input price' })
  ).toHaveValue('5')
  await selectScope(user, 'Global fallback')
  expect(
    await screen.findByRole('textbox', { name: 'Input price' })
  ).toHaveValue('1')
})

it('preserves all group overrides when saving a global fallback change', async () => {
  const { user, save } = renderPricing()
  const input = await screen.findByRole('textbox', { name: 'Input price' })
  await user.clear(input)
  await user.type(input, '2')
  await user.click(screen.getByRole('button', { name: 'Save model prices' }))
  await waitFor(() => expect(save).toHaveBeenCalled())
  expect(save.mock.calls[0]?.[1]).toMatchObject({
    changes: [
      {
        model_name: 'shared-model',
        expected_version: 'v1',
        pricing: { 'billing_setting.group_billing_expr': groupExpressions },
      },
    ],
  })
})

it('shows the configured group display label while saving the original route value', async () => {
  const { user, save } = renderPricing(false, 'GPT Primary')
  await selectScope(user, 'GPT · OpenAI · GPT Primary')
  const input = await screen.findByRole('textbox', { name: 'Input price' })
  await user.clear(input)
  await user.type(input, '9')
  await user.click(screen.getByRole('button', { name: 'Save model prices' }))
  await waitFor(() => expect(save).toHaveBeenCalled())
  const request = save.mock.calls[0]?.[1] as {
    changes: {
      pricing: { 'billing_setting.group_billing_expr': Record<string, string> }
    }[]
  }
  expect(
    request.changes[0].pricing['billing_setting.group_billing_expr']['route-a']
  ).toContain('p * 9')
  expect(
    request.changes[0].pricing['billing_setting.group_billing_expr']
  ).not.toHaveProperty('GPT Primary')
})

it('removes only the selected group override and shows inherited pricing', async () => {
  const { user, save } = renderPricing()
  await selectScope(user, 'route-a')
  await user.click(
    screen.getByRole('button', { name: 'Remove override, inherit global' })
  )
  expect(
    screen.getByText('This group inherits global fallback pricing.')
  ).toBeVisible()
  await user.click(screen.getByRole('button', { name: 'Save model prices' }))
  await waitFor(() => expect(save).toHaveBeenCalled())
  expect(save.mock.calls[0]?.[1]).toMatchObject({
    changes: [
      {
        pricing: {
          'billing_setting.billing_expr': globalExpression,
          'billing_setting.group_billing_expr': {
            'route-b': groupExpressions['route-b'],
          },
        },
      },
    ],
  })
})

it('does not create an override by viewing an inherited group', async () => {
  const { user, save } = renderPricing()
  await selectScope(user, 'route-c')
  expect(
    screen.getByText('This group inherits global fallback pricing.')
  ).toBeVisible()
  expect(
    screen.getByRole('button', { name: 'Configure group override' })
  ).toBeEnabled()
  await user.click(screen.getByRole('button', { name: 'Save model prices' }))
  await waitFor(() => expect(save).toHaveBeenCalled())
  expect(save.mock.calls[0]?.[1]).toMatchObject({
    changes: [
      { pricing: { 'billing_setting.group_billing_expr': groupExpressions } },
    ],
  })
})

it('starts a new group override from the global expression without changing existing groups', async () => {
  const { user, save } = renderPricing()
  await selectScope(user, 'route-c')
  await user.click(
    screen.getByRole('button', { name: 'Configure group override' })
  )
  const input = await screen.findByRole('textbox', { name: 'Input price' })
  expect(input).toHaveValue('1')
  await user.clear(input)
  await user.type(input, '6')
  await user.click(screen.getByRole('button', { name: 'Save model prices' }))
  await waitFor(() => expect(save).toHaveBeenCalled())
  const request = save.mock.calls[0]?.[1] as {
    changes: {
      pricing: { 'billing_setting.group_billing_expr': Record<string, string> }
    }[]
  }
  expect(
    request.changes[0].pricing['billing_setting.group_billing_expr']
  ).toMatchObject(groupExpressions)
  expect(
    request.changes[0].pricing['billing_setting.group_billing_expr']['route-c']
  ).toContain('p * 6')
})

it('retains the selected group price draft after the save request fails', async () => {
  const { user, save } = renderPricing(true)
  await selectScope(user, 'route-a')
  const input = await screen.findByRole('textbox', { name: 'Input price' })
  await user.clear(input)
  await user.type(input, '7')
  await user.click(screen.getByRole('button', { name: 'Save model prices' }))
  await waitFor(() => expect(save).toHaveBeenCalled())
  expect(await screen.findByRole('alert')).toHaveTextContent(
    'Pricing save failed'
  )
  expect(screen.getByRole('textbox', { name: 'Input price' })).toHaveValue('7')
  expect(
    screen.getByRole('combobox', { name: 'Pricing scope' })
  ).toHaveTextContent('route-a')
})
