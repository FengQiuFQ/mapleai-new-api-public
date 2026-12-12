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
  createRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { render, screen, within } from '@testing-library/react'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { Toaster } from 'sonner'
import { vi } from 'vitest'

import { api } from '@/lib/api'
import { STATUS_QUERY_KEY, type StatusData } from '@/lib/status-query'

import { ApiKeys } from '../../index'
import { getApiKeyDisplayStatus } from '../../lib/api-key-status'
import { apiKeySchema, type ApiKey } from '../../types'

/**
 * Shared fixture for tests that exercise the whole API keys page: an in-memory
 * router on the real route id, and a fake gateway that answers the requests
 * the page makes. Every network call goes through the spies it returns.
 */

export const testI18n = createInstance()
await testI18n.init({
  lng: 'en',
  resources: { en: { translation: {} } },
  initAsync: false,
})

/** Value the fake gateway returns from the reveal endpoint. */
export const REVEALED_KEY = 'fake-key-for-test-only'

export async function claimExistingKey(user: {
  click: (element: Element) => Promise<void>
  type: (element: HTMLElement, text: string) => Promise<void>
}) {
  await user.click(
    await screen.findByRole('button', { name: 'Claim existing key once' })
  )
  const dialog = within(
    await screen.findByRole('dialog', { name: 'Security verification' })
  )
  await user.type(
    dialog.getByLabelText('Password', { selector: 'input' }),
    'fixture-password'
  )
  await user.click(dialog.getByRole('button', { name: 'Verify' }))
}

export function buildKey(overrides: Partial<ApiKey> = {}): ApiKey {
  return apiKeySchema.parse({
    id: 7,
    name: 'production',
    key: 'demo********1234',
    status: 1,
    remain_quota: 40_000_000,
    used_quota: 60_000_000,
    unlimited_quota: false,
    expired_time: -1,
    created_time: 1_700_000_000,
    accessed_time: 0,
    group: 'default',
    model_limits_enabled: false,
    legacy_key_available: true,
    ...overrides,
  })
}

type KeysPageOptions = {
  keys?: ApiKey[]
  url?: string
  status?: StatusData
  groups?: Record<
    string,
    {
      desc: string
      ratio: number | string
      original_ratio?: number
      inherited?: boolean
      free_fast_enabled?: boolean
      free_fast_start_time?: string
      free_fast_end_time?: string
    }
  >
  /** Aggregated rows of rolling 24-hour log usage, keyed by `token_id`. */
  usageRows?: Array<{ token_id: number; quota: number }>
  /** Whether the user has two-factor authentication on; defaults to on. */
  twoFactorEnabled?: boolean
  mobile?: boolean
  inheritedAutoGroups?: string[]
}

const activeClients: QueryClient[] = []

/** Clears query caches created by {@link renderKeysPage}; call in afterEach. */
export function disposeKeysPages() {
  activeClients.splice(0).forEach((client) => client.clear())
}

export async function renderKeysPage(options: KeysPageOptions = {}) {
  let keys = options.keys ?? [buildKey()]
  const status = options.status ?? {}

  if (options.mobile) {
    const matchMedia = window.matchMedia
    vi.spyOn(window, 'matchMedia').mockImplementation((query) => ({
      ...matchMedia(query),
      matches: query.includes('max-width'),
    }))
  }

  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/verify/methods') {
      return {
        data: {
          success: true,
          data: {
            methods: [{ method: 'password', available: true }],
            oauth_providers: [],
            password_encryption_enabled: false,
          },
        },
      }
    }
    if (url === '/api/token/verification') {
      return {
        data: {
          success: true,
          data: {
            mode: 'auto',
            version: 0,
            required: false,
            configurable: false,
            factors: {
              password: false,
              two_fa: false,
              passkey: false,
              two_fa_locked: false,
            },
          },
        },
      }
    }
    if (url.startsWith('/api/token/search') || url.startsWith('/api/token/?')) {
      const params = new URL(url, 'http://gateway.test').searchParams
      const keyword = params.get('keyword') ?? ''
      const token = (params.get('token') ?? '').replace(/^sk-/, '')
      const group = params.get('group')
      const status = params.get('status')
      const items = keys.filter(
        (key) =>
          (!keyword || key.name === keyword) &&
          (!token || key.key === token) &&
          (!status ||
            getApiKeyDisplayStatus(key, Date.now()) === Number(status)) &&
          (group === null ||
            key.group === group ||
            (key.group === 'auto' &&
              group !== 'auto' &&
              group !== '' &&
              (key.auto_groups?.length
                ? key.auto_groups
                : (options.inheritedAutoGroups ?? [])
              ).includes(group)))
      )
      const size = Number(params.get('size') ?? 20)
      const offset = (Number(params.get('p') ?? 1) - 1) * size
      return {
        data: {
          success: true,
          data: {
            items: items.slice(offset, offset + size),
            total: items.length,
          },
        },
      }
    }
    if (url === '/api/token/auto-groups') {
      return { data: { success: true, data: { groups: [], max_count: 5 } } }
    }
    const detail = /^\/api\/token\/(\d+)$/.exec(url)
    if (detail) {
      const key = keys.find((candidate) => candidate.id === Number(detail[1]))
      return { data: { success: Boolean(key), data: key } }
    }
    if (url === '/api/token/usage-24h') {
      return {
        data: {
          success: true,
          data: {
            items: options.usageRows ?? [],
            as_of: Date.now() / 1000,
            source: 'stored_consumption_logs',
          },
        },
      }
    }
    if (url.startsWith('/api/token/')) {
      return {
        data: { success: true, data: { items: keys, total: keys.length } },
      }
    }
    if (url === '/api/user/2fa/status') {
      return {
        data: {
          success: true,
          data: {
            enabled: options.twoFactorEnabled ?? true,
            locked: false,
            backup_codes_remaining: 0,
          },
        },
      }
    }
    if (url === '/api/user/self/groups') {
      return {
        data: {
          success: true,
          data: structuredClone(
            options.groups ?? { default: { desc: 'Default', ratio: 1 } }
          ),
        },
      }
    }
    if (url === '/api/status') return { data: { success: true, data: status } }
    return { data: { success: true, data: [] } }
  })
  const post = vi.spyOn(api, 'post').mockImplementation(async (url, body) => {
    if (url === '/api/token/search') {
      const request = body as {
        token: string
        p: number
        size: number
        status?: string
        group?: string
      }
      const items = keys.filter(
        (key) =>
          key.key === request.token.replace(/^sk-/, '') &&
          (!request.status || String(key.status) === request.status) &&
          (request.group === undefined || key.group === request.group)
      )
      return {
        data: {
          success: true,
          data: {
            items: items.slice(
              (request.p - 1) * request.size,
              request.p * request.size
            ),
            total: items.length,
          },
        },
      }
    }
    if (url === '/api/verify') {
      return {
        data: {
          success: true,
          data: {
            proof_token: 'fixture-proof',
            scope: 'token.secret.manage',
            method: 'password',
            expires_at: Math.floor(Date.now() / 1000) + 60,
          },
        },
      }
    }
    if (url.endsWith('/secret/prepare')) {
      return {
        data: {
          success: true,
          data: {
            operation: {
              scope: 'token.secret.manage',
              context: {
                token_id: 7,
                action: 'claim',
                credential_version: 1,
                digest: 'a'.repeat(64),
              },
            },
          },
        },
      }
    }
    if (url.endsWith('/key')) {
      return { data: { success: true, data: { key: REVEALED_KEY } } }
    }
    if (url === '/api/token/prepare-create') {
      return {
        data: {
          success: true,
          data: {
            state: { required: false },
            operation: { scope: 'token.create', context: {} },
          },
        },
      }
    }
    if (url === '/api/token/') {
      const data = JSON.parse(String(body))
      return {
        data: {
          success: true,
          data: buildKey({ name: data.name, key: REVEALED_KEY }),
        },
      }
    }
    throw new Error(`Unexpected POST ${url}`)
  })
  // Answers both the status switch and the full update the same way the
  // gateway does: the stored key takes the sent fields.
  const put = vi.spyOn(api, 'put').mockImplementation(async (_url, data) => {
    const update = data as Partial<ApiKey> & { id: number }
    keys = keys.map((key) =>
      key.id === update.id ? apiKeySchema.parse({ ...key, ...update }) : key
    )
    return {
      data: { success: true, data: keys.find((key) => key.id === update.id) },
    }
  })
  const remove = vi.spyOn(api, 'delete').mockImplementation(async (url) => {
    const id = Number(url.split('/').at(-2))
    keys = keys.filter((key) => key.id !== id)
    return { data: { success: true } }
  })

  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  client.setQueryData(STATUS_QUERY_KEY, status)
  activeClients.push(client)

  const root = createRootRoute()
  const auth = createRoute({ getParentRoute: () => root, id: '_authenticated' })
  const keysRoute = createRoute({
    getParentRoute: () => auth,
    path: 'keys/',
    component: () => (
      <>
        <ApiKeys />
        <Toaster />
      </>
    ),
  })
  const router = createRouter({
    routeTree: root.addChildren([auth.addChildren([keysRoute])]),
    history: createMemoryHistory({
      initialEntries: [options.url ?? '/keys/'],
    }),
  })
  await router.load()
  render(
    <I18nextProvider i18n={testI18n}>
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </I18nextProvider>
  )

  return { get, post, put, remove, router, client }
}
