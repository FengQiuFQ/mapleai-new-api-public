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
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { act, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { AxiosError, AxiosHeaders } from 'axios'
import i18next from 'i18next'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { LEGAL_DOCUMENTS } from '../catalog'
import { LegalDocument } from '../legal-document'

let content = '## Your account\n\nPublished account terms.'
let failed = false
const clients: QueryClient[] = []

function response(data: unknown, status = 200) {
  return {
    data,
    status,
    statusText: 'OK',
    headers: {},
    config: { headers: new AxiosHeaders() },
  }
}

beforeEach(() => {
  content = '## Your account\n\nPublished account terms.'
  failed = false
  vi.spyOn(api, 'get').mockImplementation(async (url, options) => {
    if (url === '/api/status') {
      return response({
        success: true,
        data: {
          system_name: 'Example Service',
          legal_documents: LEGAL_DOCUMENTS.map((item) => item.id),
        },
      })
    }
    if (url === '/api/notice') return response({ success: true, data: '' })
    if (String(url).startsWith('/api/legal/')) {
      if (failed) {
        throw new AxiosError(
          'Request failed',
          'ERR_BAD_RESPONSE',
          undefined,
          undefined,
          response({ success: false }, 503)
        )
      }
      const params = options?.params
      const chinese =
        typeof params === 'object' &&
        params !== null &&
        'lang' in params &&
        String(params.lang).startsWith('zh')
      return response({
        success: true,
        data: {
          id: 'terms',
          content: chinese ? '## 账户\n\n中文服务条款。' : content,
          locale: chinese ? 'zh' : 'en',
          builtin: true,
          updated_at: '2026-12-12',
        },
      })
    }
    return response({ success: true, data: {} })
  })
})

afterEach(async () => {
  clients.splice(0).forEach((client) => client.clear())
  localStorage.clear()
  useSystemConfigStore.setState(useSystemConfigStore.getInitialState(), true)
  await i18next.changeLanguage('en')
  i18next.removeResourceBundle('zh', 'translation')
})

async function renderDocument(documentId = 'terms') {
  const client = new QueryClient({
    defaultOptions: { queries: { retryDelay: 0 } },
  })
  clients.push(client)
  const router = createRouter({
    routeTree: createRootRoute({
      component: () => <LegalDocument documentId={documentId} />,
    }),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  await router.load()
  return render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
}

it('shows the document, date and eight reachable links in a scrollable mobile navigation', async () => {
  await renderDocument()
  expect(await screen.findByText('Published account terms.')).toBeVisible()
  expect(screen.getByRole('article')).toHaveAccessibleName('Terms of Service')
  expect(screen.getByText('12/12/2026')).toHaveAttribute(
    'datetime',
    '2026-12-12'
  )
  const navigation = screen.getByRole('navigation', { name: 'Legal documents' })
  expect(within(navigation).getAllByRole('link')).toHaveLength(8)
  expect(navigation).toHaveClass('overflow-x-auto')
  expect(
    within(navigation).getByRole('link', { name: 'Terms of Service' })
  ).toHaveAttribute('aria-current', 'page')
})

it('loads the selected language when the reader changes language', async () => {
  await renderDocument()
  expect(await screen.findByText('Published account terms.')).toBeVisible()
  i18next.addResourceBundle('zh', 'translation', {
    'Terms of Service': '服务条款',
  })
  await act(async () => {
    await i18next.changeLanguage('zh')
  })
  expect(await screen.findByText('中文服务条款。')).toBeVisible()
  expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent(
    '服务条款'
  )
  expect(screen.queryByText('Published account terms.')).not.toBeInTheDocument()
})

it('opens configured external documents with a clear link and isolated new tab', async () => {
  content = 'https://documents.example/terms'
  await renderDocument()
  expect(
    await screen.findByRole('link', { name: 'View document' })
  ).toHaveAttribute('href', content)
  expect(screen.getByRole('link', { name: 'View document' })).toHaveAttribute(
    'rel',
    'noopener noreferrer'
  )
})

it('offers retry after a fetch failure and displays the recovered document', async () => {
  failed = true
  await renderDocument()
  expect(await screen.findByText('Failed to load document')).toBeVisible()
  failed = false
  await userEvent.setup().click(screen.getByRole('button', { name: 'Retry' }))
  expect(await screen.findByText('Published account terms.')).toBeVisible()
})

it('shows an unavailable state for a route outside the catalog', async () => {
  await renderDocument('missing')
  expect(await screen.findByText('Document not available')).toBeVisible()
  expect(screen.queryByText('Published account terms.')).not.toBeInTheDocument()
})
