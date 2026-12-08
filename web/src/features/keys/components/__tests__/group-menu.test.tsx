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
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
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

async function openMenu() {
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
  fireEvent.click(screen.getByRole('combobox'))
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
