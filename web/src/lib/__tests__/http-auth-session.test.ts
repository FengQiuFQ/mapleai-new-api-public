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
import { AxiosError, type InternalAxiosRequestConfig } from 'axios'
import { toast } from 'sonner'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { login } from '@/features/auth/api'
import { applyAuthBundle, refreshAuthentication } from '@/lib/auth-session'
import { api } from '@/lib/http-client'
import { useAuthStore, type AuthBundle } from '@/stores/auth-store'

const originalAdapter = api.defaults.adapter
const original: AuthBundle = {
  access_token: 'old-access',
  token_type: 'Bearer',
  access_expires_at: 2_000_000_000,
  user: { id: 1, username: 'first-user', role: 1 },
  session: {
    sid: 'first-session',
    current: true,
    login_method: 'password',
    ip: '',
    user_agent: '',
    created_at: 1,
    last_active_at: 1,
    expires_at: 2_000_000_000,
  },
}
const next: AuthBundle = {
  ...original,
  access_token: 'new-access',
  user: { id: 2, username: 'second-user', role: 1 },
  session: { ...original.session, sid: 'second-session' },
}

beforeEach(() => {
  window.history.replaceState({}, '', '/sign-in')
  useAuthStore.getState().auth.reset()
})

afterEach(() => {
  api.defaults.adapter = originalAdapter
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  useAuthStore.getState().auth.reset()
  window.history.replaceState({}, '', '/')
})

function unauthorized(config: InternalAxiosRequestConfig): AxiosError {
  return new AxiosError('HTTP 401', 'ERR_BAD_REQUEST', config, undefined, {
    data: {
      success: false,
      code: 'AUTH_INVALID_CREDENTIALS',
      message: 'Username or password is incorrect, or user has been banned',
    },
    status: 401,
    statusText: 'Unauthorized',
    headers: {},
    config,
  })
}

function mockRefresh(bundle: AuthBundle): void {
  vi.spyOn(XMLHttpRequest.prototype, 'send').mockImplementation(function (
    this: XMLHttpRequest
  ) {
    Object.defineProperties(this, {
      status: { value: 200, configurable: true },
      statusText: { value: 'OK', configurable: true },
      responseText: {
        value: JSON.stringify({ success: true, data: bundle }),
        configurable: true,
      },
      readyState: { value: 4, configurable: true },
    })
    this.onloadend?.(new ProgressEvent('loadend'))
  })
}

it('keeps a rejected anonymous login as a credential error without announcing session expiry', async () => {
  const notify = vi.spyOn(toast, 'error').mockReturnValue('error')
  const refresh = vi
    .spyOn(XMLHttpRequest.prototype, 'send')
    .mockImplementation(() => {
      throw new Error('Unexpected refresh')
    })
  api.defaults.adapter = async (config) => {
    throw unauthorized(config)
  }

  await expect(
    login({ username: 'user', password: 'incorrect-password' })
  ).rejects.toMatchObject({
    response: { data: { code: 'AUTH_INVALID_CREDENTIALS' } },
  })

  expect(refresh).not.toHaveBeenCalled()
  expect(notify).not.toHaveBeenCalled()
})

it.each([false, true])(
  'preserves a newer login when an older request returns 401 (already retried: %s)',
  async (authRetry) => {
    applyAuthBundle(original, false)
    const notify = vi.spyOn(toast, 'error').mockReturnValue('error')
    const refresh = vi
      .spyOn(XMLHttpRequest.prototype, 'send')
      .mockImplementation(() => {
        throw new Error('Unexpected refresh')
      })
    let rejectRequest!: (reason: unknown) => void
    let started!: () => void
    const dispatched = new Promise<void>((resolve) => {
      started = resolve
    })
    const adapter = vi.fn(
      (config: InternalAxiosRequestConfig) =>
        new Promise<never>((_resolve, reject) => {
          rejectRequest = () => reject(unauthorized(config))
          started()
        })
    )
    api.defaults.adapter = adapter
    const request = api.post('/api/user/self', {}, { authRetry })
    const result = expect(request).rejects.toMatchObject({
      response: { status: 401 },
    })
    await dispatched

    applyAuthBundle(next, false)
    rejectRequest(undefined)
    await result

    expect(useAuthStore.getState().auth.session?.sid).toBe(next.session.sid)
    expect(useAuthStore.getState().auth.accessToken).toBe(next.access_token)
    expect(adapter).toHaveBeenCalledTimes(1)
    expect(refresh).not.toHaveBeenCalled()
    expect(notify).not.toHaveBeenCalled()
  }
)

it('does not replay a request under another account recovered by refresh', async () => {
  applyAuthBundle(original, false)
  mockRefresh(next)
  const notify = vi.spyOn(toast, 'error').mockReturnValue('error')
  const adapter = vi.fn(async (config: InternalAxiosRequestConfig) => {
    if (!config.authRetry) throw unauthorized(config)
    return { data: {}, status: 200, statusText: 'OK', headers: {}, config }
  })
  api.defaults.adapter = adapter

  await expect(api.post('/api/user/self', {})).rejects.toMatchObject({
    response: { status: 401 },
  })

  expect(adapter).toHaveBeenCalledTimes(1)
  expect(useAuthStore.getState().auth.session?.sid).toBe(next.session.sid)
  expect(notify).not.toHaveBeenCalled()
})

it('still clears the current session when its retried request is rejected', async () => {
  applyAuthBundle(original, false)
  const notify = vi.spyOn(toast, 'error').mockReturnValue('error')
  api.defaults.adapter = async (config) => {
    throw unauthorized(config)
  }

  await expect(
    api.post('/api/user/self', {}, { authRetry: true })
  ).rejects.toMatchObject({ response: { status: 401 } })

  expect(useAuthStore.getState().auth.session).toBeNull()
  expect(notify.mock.calls.map(([message]) => message)).toEqual([
    'Session expired!',
  ])
})

it('starts explicit credential login without the old bearer and aborts its pending refresh', async () => {
  applyAuthBundle({ ...original, access_expires_at: 1 }, false)
  const refreshRequests: XMLHttpRequest[] = []
  let started!: () => void
  const dispatched = new Promise<void>((resolve) => {
    started = resolve
  })
  vi.spyOn(XMLHttpRequest.prototype, 'send').mockImplementation(function (
    this: XMLHttpRequest
  ) {
    refreshRequests.push(this)
    started()
  })
  const abort = vi.spyOn(XMLHttpRequest.prototype, 'abort')
  const pendingRefresh = refreshAuthentication()
  await dispatched
  let authorization: unknown
  api.defaults.adapter = async (config) => {
    authorization = config.headers.get('Authorization')
    return {
      data: { success: true, data: next },
      status: 200,
      statusText: 'OK',
      headers: {},
      config,
    }
  }

  const response = await login({
    username: 'second-user',
    password: 'correct-password',
  })

  expect(authorization).toBeUndefined()
  expect(useAuthStore.getState().auth.session).toBeNull()
  expect(abort).toHaveBeenCalledOnce()
  expect((await pendingRefresh).kind).toBe('transient_error')
  applyAuthBundle(response.data as AuthBundle, false)
  const oldRefresh = refreshRequests[0]
  Object.defineProperties(oldRefresh, {
    status: { value: 200, configurable: true },
    responseText: {
      value: JSON.stringify({ success: true, data: original }),
      configurable: true,
    },
    readyState: { value: 4, configurable: true },
  })
  oldRefresh.onloadend?.(new ProgressEvent('loadend'))
  expect(useAuthStore.getState().auth.session?.sid).toBe(next.session.sid)
})

it('settles a refresh waiting on the browser lock when a new credential login cancels it', async () => {
  const navigatorFixture = Object.create(navigator) as Navigator
  Object.defineProperty(navigatorFixture, 'locks', {
    value: {
      request: (_name: string, options: LockOptions) =>
        new Promise((_resolve, reject) => {
          options.signal?.addEventListener(
            'abort',
            () => reject(new DOMException('Aborted', 'AbortError')),
            { once: true }
          )
        }),
    },
  })
  vi.stubGlobal('navigator', navigatorFixture)
  api.defaults.adapter = async (config) => ({
    data: { success: true, data: next },
    status: 200,
    statusText: 'OK',
    headers: {},
    config,
  })
  const pendingRefresh = refreshAuthentication()

  await login({ username: 'second-user', password: 'correct-password' })

  expect((await pendingRefresh).kind).toBe('transient_error')
  expect(useAuthStore.getState().auth.bootstrapState).toBe('complete')
})
