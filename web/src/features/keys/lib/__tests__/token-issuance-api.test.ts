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
import { AxiosError, AxiosHeaders } from 'axios'
import { afterEach, describe, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import {
  issueApiKey,
  performTokenSecret,
  prepareTokenIssuance,
  prepareTokenSecret,
  searchApiKeys,
  setTokenVerification,
  TokenCreationError,
} from '../../api'

const BODY = '{ "name": "production", "request_id": "fixture-request-id" }'
const PROOF = 'fixture-single-use-proof'
const SECRET = 'sk-search-fixture-0123456789abcdef'

function httpError(status: number): AxiosError {
  return new AxiosError(
    'fixture request failed',
    'ERR_BAD_RESPONSE',
    undefined,
    undefined,
    {
      status,
      statusText: 'Fixture',
      config: { headers: new AxiosHeaders() },
      headers: new AxiosHeaders(),
      data: {
        success: false,
        code: 'FIXTURE_REJECTED',
        message: 'fixture rejection',
      },
    }
  )
}

afterEach(() => {
  vi.restoreAllMocks()
})

describe('token issuance and secret API transport contracts', () => {
  test.each(['create', 'rotate'] as const)(
    '%s preparation preserves the exact JSON body and single-use transport',
    async (action) => {
      const post = vi.spyOn(api, 'post').mockResolvedValue({
        data: { success: true, data: { prepared: true } },
      })
      const signal = new AbortController().signal

      await prepareTokenIssuance(action, 7, BODY, signal)

      expect(post).toHaveBeenCalledWith(
        action === 'create'
          ? '/api/token/prepare-create'
          : '/api/token/7/prepare-rotate',
        BODY,
        {
          headers: { 'Content-Type': 'application/json' },
          signal,
          singleUseAuthorization: true,
          skipBusinessError: true,
          skipErrorHandler: true,
        }
      )
    }
  )

  test.each([PROOF, undefined])(
    'creation sends optional proof=%s without changing request bytes or request_id',
    async (proof) => {
      const created = {
        id: 7,
        name: 'production',
        key: 'fixture-new-key',
        created_from_replay: false,
      }
      const post = vi
        .spyOn(api, 'post')
        .mockResolvedValue({ data: { success: true, data: created } })
      const signal = new AbortController().signal

      await expect(issueApiKey(BODY, proof, signal)).resolves.toEqual(created)

      expect(post).toHaveBeenCalledWith('/api/token/', BODY, {
        headers: {
          'Content-Type': 'application/json',
          ...(proof ? { 'X-Security-Proof': proof } : {}),
        },
        signal,
        singleUseAuthorization: true,
        skipBusinessError: true,
        skipErrorHandler: true,
      })
      expect(post).toHaveBeenCalledTimes(1)
    }
  )

  test('secret preparation binds action separately while preserving the exact opaque envelope bytes', async () => {
    const body = '{ "version": 1, "sealed": "fixture-ciphertext" }'
    const post = vi
      .spyOn(api, 'post')
      .mockResolvedValue({ data: { success: true, data: { prepared: true } } })
    const signal = new AbortController().signal

    await prepareTokenSecret(7, 'seal', body, signal)

    expect(post).toHaveBeenCalledWith('/api/token/7/secret/prepare', body, {
      headers: { 'Content-Type': 'application/json' },
      params: { action: 'seal' },
      signal,
      singleUseAuthorization: true,
      skipBusinessError: true,
      skipErrorHandler: true,
    })
  })

  test.each([
    ['read', 'post', '/api/token/7/secret/read'],
    ['seal', 'put', '/api/token/7/secret'],
    ['delete', 'delete', '/api/token/7/secret'],
    ['claim', 'post', '/api/token/7/key'],
    ['rotate', 'post', '/api/token/7/rotate'],
  ] as const)(
    '%s spends its proof on the intended method and route only',
    async (action, method, path) => {
      const send = vi
        .spyOn(api, method)
        .mockResolvedValue({ data: { success: true, data: null } })
      const signal = new AbortController().signal
      const options = {
        headers: {
          'Content-Type': 'application/json',
          'X-Security-Proof': PROOF,
        },
        signal,
        singleUseAuthorization: true,
        skipBusinessError: true,
        skipErrorHandler: true,
      }

      await performTokenSecret(7, action, BODY, PROOF, signal)

      if (method === 'delete') {
        expect(send).toHaveBeenCalledWith(path, { ...options, data: BODY })
      } else expect(send).toHaveBeenCalledWith(path, BODY, options)
      expect(send).toHaveBeenCalledTimes(1)
    }
  )

  test('preference updates carry expected_version, proof, and single-use policy together', async () => {
    const put = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true, data: { changed: true } } })
    const signal = new AbortController().signal
    const payload = { mode: 'off' as const, expected_version: 4 }

    await setTokenVerification(payload, PROOF, signal)

    expect(put).toHaveBeenCalledWith('/api/token/verification', payload, {
      headers: { 'X-Security-Proof': PROOF },
      signal,
      singleUseAuthorization: true,
      skipBusinessError: true,
      skipErrorHandler: true,
    })
  })

  test('an explicit business rejection is known and preserves its stable error code', async () => {
    vi.spyOn(api, 'post').mockResolvedValue({
      data: {
        success: false,
        code: 'FIXTURE_REJECTED',
        message: 'fixture rejection',
      },
    })

    await expect(
      issueApiKey(BODY, PROOF, new AbortController().signal)
    ).rejects.toMatchObject({
      outcomeUnknown: false,
      code: 'FIXTURE_REJECTED',
    })
  })

  test.each([400, 403, 408, 409, 429])(
    'HTTP %s rejects creation definitively without an automatic retry',
    async (status) => {
      const post = vi.spyOn(api, 'post').mockRejectedValue(httpError(status))

      await expect(
        issueApiKey(BODY, PROOF, new AbortController().signal)
      ).rejects.toMatchObject({
        outcomeUnknown: false,
        code: 'FIXTURE_REJECTED',
      })
      expect(post).toHaveBeenCalledTimes(1)
    }
  )

  test.each([500, 502])(
    'HTTP %s keeps creation outcome unknown and never replays the submission',
    async (status) => {
      const post = vi.spyOn(api, 'post').mockRejectedValue(httpError(status))

      await expect(
        issueApiKey(BODY, PROOF, new AbortController().signal)
      ).rejects.toMatchObject({ outcomeUnknown: true })
      expect(post).toHaveBeenCalledTimes(1)
    }
  )

  test('no HTTP response remains unknown in the dedicated creation error type', async () => {
    const post = vi
      .spyOn(api, 'post')
      .mockRejectedValue(
        new AxiosError('fixture connection lost', 'ERR_NETWORK')
      )
    const failure: unknown = await issueApiKey(
      BODY,
      PROOF,
      new AbortController().signal
    ).catch((error: unknown) => error)

    expect(failure).toBeInstanceOf(TokenCreationError)
    expect(failure).toMatchObject({ outcomeUnknown: true })
    expect(post).toHaveBeenCalledTimes(1)
  })

  test.each([
    { success: true },
    {
      success: true,
      data: { id: 0, name: 'production', key: 'fixture-new-key' },
    },
    { success: true, data: { id: 7, name: 'production' } },
    { message: 'fixture unexpected proxy response' },
  ])(
    'a response without a decisive creation receipt retains unknown outcome: %j',
    async (data) => {
      vi.spyOn(api, 'post').mockResolvedValue({ data })

      await expect(
        issueApiKey(BODY, PROOF, new AbortController().signal)
      ).rejects.toMatchObject({ outcomeUnknown: true })
    }
  )

  test('secret search uses only POST body and never puts the key into the URL', async () => {
    const result = { success: true, data: { items: [], total: 0 } }
    const get = vi.spyOn(api, 'get')
    const post = vi.spyOn(api, 'post').mockResolvedValue({ data: result })
    const signal = new AbortController().signal
    const params = {
      token: SECRET,
      p: 2,
      size: 20,
      status: '1',
      group: 'default',
    }

    await expect(searchApiKeys(params, signal)).resolves.toEqual(result)

    expect(post).toHaveBeenCalledWith('/api/token/search', params, {
      signal,
      disableDuplicate: true,
    })
    expect(get).not.toHaveBeenCalled()
    expect(post.mock.calls[0]?.[0]).not.toContain(SECRET)
    expect(post.mock.calls[0]?.[0]).not.toContain('token=')
  })
})
