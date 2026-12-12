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
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { afterEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { useUserGroupOptions } from '../../hooks/use-user-groups'
import { ApiKeyGroupCombobox } from '../api-key-group-combobox'

const i18n = createInstance()
await i18n.use(initReactI18next).init({ lng: 'en', resources: {} })
let client: QueryClient
afterEach(() => {
  client?.clear()
  vi.restoreAllMocks()
})

function Menu(props: { onChange: (value: string) => void }) {
  const options = useUserGroupOptions()
  return (
    <ApiKeyGroupCombobox
      options={options}
      value='route-b'
      onValueChange={props.onChange}
    />
  )
}

async function openMenu(checkTrigger?: (trigger: HTMLElement) => void) {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        'route-b': {
          platform: 'openai',
          label: 'GPT Priority',
          order: 20,
          desc: 'Fast access',
          ratio: 0.5,
          original_ratio: 0.75,
        },
        'route-a': {
          platform: 'anthropic',
          label: 'Claude Standard',
          order: 0,
          desc: 'Standard access',
          ratio: 1,
        },
        'route-c': {
          platform: 'openai',
          label: 'GPT Standard',
          order: 10,
          ratio: 1,
          original_ratio: 1,
        },
        'route-hidden': {
          platform: 'openai',
          label: 'Hidden route',
          hidden: true,
          ratio: 1,
        },
      },
    },
  })
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const onChange = vi.fn()
  render(
    <QueryClientProvider client={client}>
      <I18nextProvider i18n={i18n}>
        <Menu onChange={onChange} />
      </I18nextProvider>
    </QueryClientProvider>
  )
  await waitFor(() =>
    expect(screen.getByRole('combobox')).toHaveTextContent('GPT Priority')
  )
  const trigger = screen.getByRole('combobox')
  checkTrigger?.(trigger)
  fireEvent.click(trigger)
  await waitFor(() => expect(screen.getByText('Anthropic')).toBeVisible())
  return onChange
}

test('list menu uses provider sections, configured labels and order while hiding display-only routes', async () => {
  await openMenu()
  expect(screen.getByText('Anthropic')).toBeVisible()
  expect(screen.getByText('OpenAI', { selector: 'span' })).toBeVisible()
  expect(screen.getAllByRole('option').map((item) => item.textContent)).toEqual(
    [
      expect.stringContaining('Claude Standard'),
      expect.stringContaining('GPT Standard'),
      expect.stringContaining('GPT Priority'),
    ]
  )
  expect(screen.queryByText('Hidden route')).not.toBeInTheDocument()
})

test('a personal rate shows the crossed-out base and final rate on the trigger and menu only when lower', async () => {
  const checkDiscount = (item: HTMLElement) => {
    const original = within(item).getByText('0.75x', { selector: 'del' })
    expect(original.parentElement).toHaveTextContent(/^0[.]75x\s*0[.]5x$/)
    expect(within(item).getByText('0.5x', { selector: 'strong' })).toBeVisible()
  }
  await openMenu(checkDiscount)
  checkDiscount(screen.getByRole('option', { name: /GPT Priority/ }))
  expect(
    screen.getByRole('option', { name: /GPT Standard/ }).querySelector('del')
  ).toBeNull()
  expect(
    screen.getByRole('option', { name: /Claude Standard/ }).querySelector('del')
  ).toBeNull()
})

test('search finds the provider category and selection submits the original routing value', async () => {
  const onChange = await openMenu()
  fireEvent.change(screen.getByPlaceholderText('Search...'), {
    target: { value: 'OpenAI' },
  })
  expect(
    screen.queryByRole('option', { name: /Claude Standard/ })
  ).not.toBeInTheDocument()
  fireEvent.click(screen.getByRole('option', { name: /GPT Standard/ }))
  expect(onChange).toHaveBeenCalledWith('route-c')
})
