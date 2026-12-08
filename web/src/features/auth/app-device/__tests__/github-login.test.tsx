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
  Outlet,
  RouterProvider,
} from '@tanstack/react-router'
import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { StrictMode } from 'react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { STATUS_QUERY_KEY } from '@/lib/status-query'
import { Route as DeviceRoute } from '@/routes/(auth)/device'
import { Route as SignInRoute } from '@/routes/(auth)/sign-in'
import { Route as CallbackRoute } from '@/routes/oauth/$provider'
import { useAuthStore, type AuthBundle } from '@/stores/auth-store'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { rememberOAuthLoginRedirect } from '../../lib/oauth-callback-mode'

vi.mock('@/lib/auth-session', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/auth-session')>()),
  resolveAuthentication: vi.fn(),
}))

const deviceURL = '/device?code=ABCD-EFGH&provider=github'
const originalAuth = useAuthStore.getState()
const originalConfig = useSystemConfigStore.getState()
const bundle: AuthBundle = {
  access_token: 'fixture-access',
  token_type: 'Bearer',
  access_expires_at: 9999999999,
  user: { id: 42, username: 'browser-owner', role: 1 },
  session: {
    sid: 'fixture-session',
    current: true,
    login_method: 'github',
    ip: '',
    user_agent: '',
    created_at: 1,
    last_active_at: 1,
    expires_at: 9999999999,
  },
}
let solve: ((value: string) => void) | undefined

function renderDeviceFlow(
  path: string,
  status: Record<string, unknown> = {},
  strict = false
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  client.setQueryData(STATUS_QUERY_KEY, {
    github_oauth: true,
    github_client_id: 'fixture-client',
    passkey_login: true,
    ...status,
  })
  const root = createRootRoute({ component: Outlet })
  const auth = createRoute({
    getParentRoute: () => root,
    id: '(auth)',
    component: Outlet,
  })
  const device = createRoute({
    getParentRoute: () => auth,
    path: 'device',
    validateSearch: DeviceRoute.options.validateSearch,
    beforeLoad: async (context) => {
      await (
        DeviceRoute.options.beforeLoad as (value: unknown) => Promise<void>
      )(context)
    },
    component: DeviceRoute.options.component,
  })
  const signIn = createRoute({
    getParentRoute: () => auth,
    path: 'sign-in',
    validateSearch: SignInRoute.options.validateSearch,
    beforeLoad: async (context) => {
      await (
        SignInRoute.options.beforeLoad as (value: unknown) => Promise<void>
      )(context)
    },
    component: SignInRoute.options.component,
  })
  const callback = createRoute({
    getParentRoute: () => root,
    path: 'oauth/$provider',
    component: CallbackRoute.options.component,
  })
  const dashboard = createRoute({
    getParentRoute: () => root,
    path: 'dashboard',
    component: () => <div>Dashboard destination</div>,
  })
  const router = createRouter({
    routeTree: root.addChildren([
      auth.addChildren([device, signIn]),
      callback,
      dashboard,
    ]),
    history: createMemoryHistory({ initialEntries: [path] }),
  })
  const page = (
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  const view = render(strict ? <StrictMode>{page}</StrictMode> : page)
  return { router, ...view }
}

beforeEach(() => {
  useAuthStore.getState().auth.reset('complete')
  useSystemConfigStore.getState().setLoading(false)
  window.sessionStorage.clear()
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  vi.spyOn(window, 'open').mockReturnValue(null)
  window.turnstile = {
    render: (_element, options) => {
      solve = (value) => {
        if (typeof options.callback === 'function') options.callback(value)
      }
    },
  }
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/oauth/github') {
      return { data: { success: true, data: bundle } }
    }
    if (url === '/api/app/device/authorization') {
      return {
        data: {
          success: true,
          data: {
            request_id: 'fixture-request',
            user_code: 'ABCD-EFGH',
            device_name: 'Desktop fixture',
            client: 'maple_code',
            expires_at: 9999999999,
            operation: {
              scope: 'app.device.authorize',
              context: { request_id: 'fixture-request' },
            },
          },
        },
      }
    }
    throw new Error(`Unexpected fixture GET: ${url}`)
  })
  vi.spyOn(api, 'post').mockImplementation(async (url) => {
    if (url === '/api/oauth/state') {
      return {
        data: {
          success: true,
          data: {
            flow_token: 'fixture-state',
            authorization_url: 'https://oauth.example/authorize',
          },
        },
      }
    }
    if (url === '/api/user/auth/logout') {
      return { data: { success: true } }
    }
    throw new Error(`Unexpected fixture POST: ${url}`)
  })
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  useAuthStore.setState(originalAuth, true)
  useSystemConfigStore.setState(originalConfig, true)
  window.sessionStorage.clear()
  delete window.turnstile
  solve = undefined
})

it('carries the device code and GitHub hint to sign-in without starting OAuth', async () => {
  const { router } = renderDeviceFlow(deviceURL)
  const github = await screen.findByRole('button', {
    name: 'Continue with GitHub',
  })
  const password = screen.getByLabelText('Username or Email')
  expect(router.state.location.search).toMatchObject({
    redirect: deviceURL,
    provider: 'github',
  })
  expect(
    github.compareDocumentPosition(password) & Node.DOCUMENT_POSITION_FOLLOWING
  ).toBeTruthy()
  expect(api.post).not.toHaveBeenCalled()
  expect(window.open).not.toHaveBeenCalled()
})

it('requires the existing human check before GitHub state issuance and preserves the return URL', async () => {
  renderDeviceFlow(deviceURL, {
    turnstile_check: true,
    turnstile_site_key: 'fixture-site',
  })
  const github = await screen.findByRole('button', {
    name: 'Continue with GitHub',
  })
  await userEvent.click(github)
  expect(api.post).not.toHaveBeenCalled()
  act(() => solve?.('fixture-human-proof'))
  await userEvent.click(github)
  await waitFor(() => expect(window.open).toHaveBeenCalled())
  expect(api.post).toHaveBeenCalledWith(
    '/api/oauth/state',
    expect.objectContaining({ provider: 'github', intent: 'login' }),
    expect.objectContaining({
      headers: { 'X-Turnstile-Token': 'fixture-human-proof' },
    })
  )
  expect(
    window.sessionStorage.getItem('oauth_login_redirect:fixture-state')
  ).toBe(deviceURL)
})

it('returns a successful GitHub callback to the exact device and requires explicit approval', async () => {
  rememberOAuthLoginRedirect('fixture-state', deviceURL)
  const { router } = renderDeviceFlow(
    '/oauth/github?code=fixture-code&state=fixture-state'
  )
  expect(await screen.findByText('Desktop fixture')).toBeInTheDocument()
  expect(router.state.location.href).toBe(deviceURL)
  expect(screen.getByText('browser-owner')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Authorize' })).toBeEnabled()
  expect(api.post).not.toHaveBeenCalled()
  expect(
    window.sessionStorage.getItem('oauth_login_redirect:fixture-state')
  ).toBeNull()
})

it('uses the current browser account without starting GitHub or silently approving', async () => {
  useAuthStore.getState().auth.setBundle(bundle)
  renderDeviceFlow(deviceURL)
  expect(await screen.findByText('browser-owner')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Authorize' })).toBeEnabled()
  expect(api.post).not.toHaveBeenCalled()
  expect(window.open).not.toHaveBeenCalled()
})

it.each([
  'access_denied',
  'exchange_failure',
  'network_failure',
  'missing_code',
])(
  'preserves the pending device after GitHub %s without approving or authenticating',
  async (failure) => {
    if (failure === 'network_failure') {
      vi.mocked(api.get).mockRejectedValue(new Error('Fixture network failure'))
    } else {
      vi.mocked(api.get).mockResolvedValue({
        data: { success: false, message: 'OAuth failed' },
      })
    }
    rememberOAuthLoginRedirect('fixture-state', deviceURL)
    let query = 'code=fixture-code'
    if (failure === 'access_denied') query = 'error=access_denied'
    if (failure === 'missing_code') query = ''
    const { router } = renderDeviceFlow(
      `/oauth/github?${query}&state=fixture-state`
    )
    expect(
      await screen.findByRole('button', { name: 'Continue with GitHub' })
    ).toBeEnabled()
    expect(router.state.location.search).toMatchObject({
      redirect: deviceURL,
      provider: 'github',
    })
    expect(useAuthStore.getState().auth.user).toBeNull()
    expect(api.post).not.toHaveBeenCalled()
    expect(
      window.sessionStorage.getItem('oauth_login_redirect:fixture-state')
    ).toBeNull()
  }
)

it('retains missing-code recovery through StrictMode effect replay', async () => {
  rememberOAuthLoginRedirect('fixture-state', deviceURL)
  const { router } = renderDeviceFlow(
    '/oauth/github?state=fixture-state',
    {},
    true
  )
  expect(
    await screen.findByRole('button', { name: 'Continue with GitHub' })
  ).toBeEnabled()
  expect(router.state.location.search).toMatchObject({
    redirect: deviceURL,
    provider: 'github',
  })
  expect(useAuthStore.getState().auth.user).toBeNull()
  expect(api.get).not.toHaveBeenCalled()
  expect(api.post).not.toHaveBeenCalled()
  expect(
    window.sessionStorage.getItem('oauth_login_redirect:fixture-state')
  ).toBeNull()
})

it('keeps hinted GitHub disabled until the existing legal consent is accepted', async () => {
  renderDeviceFlow(deviceURL, { user_agreement_enabled: true })
  const github = await screen.findByRole('button', {
    name: 'Continue with GitHub',
  })
  expect(github).toBeDisabled()
  expect(api.post).not.toHaveBeenCalled()
  await userEvent.click(screen.getByRole('checkbox'))
  expect(github).toBeEnabled()
  expect(api.post).not.toHaveBeenCalled()
})

it('keeps password login available when GitHub is disabled despite the hint', async () => {
  renderDeviceFlow(deviceURL, { github_oauth: false })
  expect(await screen.findByLabelText('Username or Email')).toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Continue with GitHub' })
  ).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Sign in' })).toBeEnabled()
  expect(api.post).not.toHaveBeenCalled()
})

it('ignores an unknown provider supplied directly to sign-in without hiding other login methods', async () => {
  renderDeviceFlow(
    `/sign-in?provider=unknown&redirect=${encodeURIComponent(deviceURL)}`
  )
  const password = await screen.findByLabelText('Username or Email')
  const github = screen.getByRole('button', { name: 'Continue with GitHub' })
  expect(
    password.compareDocumentPosition(github) & Node.DOCUMENT_POSITION_FOLLOWING
  ).toBeTruthy()
  expect(api.post).not.toHaveBeenCalled()
})

it('rejects an external redirect on a failed callback and consumes the remembered destination', async () => {
  vi.mocked(api.get).mockResolvedValue({
    data: { success: false, message: 'OAuth failed' },
  })
  rememberOAuthLoginRedirect('fixture-state', deviceURL)
  const external = encodeURIComponent('https://outside.example/device')
  const { router } = renderDeviceFlow(
    `/oauth/github?error=access_denied&state=fixture-state&redirect=${external}`
  )
  await screen.findByRole('button', { name: 'Continue with GitHub' })
  expect(router.state.location.search.redirect).toBeUndefined()
  expect(
    window.sessionStorage.getItem('oauth_login_redirect:fixture-state')
  ).toBeNull()
  expect(useAuthStore.getState().auth.user).toBeNull()
})

it('ignores an unknown provider and keeps the normal login layout', async () => {
  const { router } = renderDeviceFlow('/device?code=ABCD-EFGH&provider=unknown')
  const password = await screen.findByLabelText('Username or Email')
  const github = screen.getByRole('button', { name: 'Continue with GitHub' })
  expect(router.state.location.search.provider).toBeUndefined()
  expect(
    password.compareDocumentPosition(github) & Node.DOCUMENT_POSITION_FOLLOWING
  ).toBeTruthy()
  expect(api.post).not.toHaveBeenCalled()
})

it('rejects an external redirect after GitHub login instead of forwarding credentials', async () => {
  rememberOAuthLoginRedirect(
    'fixture-state',
    'https://outside.example/device?code=ABCD-EFGH'
  )
  const { router } = renderDeviceFlow(
    '/oauth/github?code=fixture-code&state=fixture-state'
  )
  expect(await screen.findByText('Dashboard destination')).toBeInTheDocument()
  expect(router.state.location.pathname).toBe('/dashboard')
})
