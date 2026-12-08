/* Copyright (C) 2023-2026 QuantumNous. AGPL-3.0-or-later. */
import { afterEach, expect, it, vi } from 'vitest'

import { buildHumanVerificationRequest } from '@/components/human-verification/request'
import { api } from '@/lib/api'
import { AuthOperationError } from '@/lib/secure-verification'

import { wechatLoginByCode } from '../api'
import { beginPasskeyLogin, finishPasskeyLogin } from '../passkey/api'
import { requestPasskeyAssertion } from '../passkey/assertion'

afterEach(() => {
  vi.restoreAllMocks()
  localStorage.clear()
})

const verification = buildHumanVerificationRequest({
  turnstile: 'single-use-proof',
  cap: '',
})

it.each([undefined, 'invite'])(
  'carries WeChat proof in a header with invitation %s',
  async (invitation) => {
    const get = vi.spyOn(api, 'get').mockResolvedValue({
      data: { success: false, code: 'HUMAN_CHECK_FAILED' },
    } as never)
    const post = vi.spyOn(api, 'post').mockResolvedValue({
      data: { success: false, code: 'HUMAN_CHECK_FAILED' },
    } as never)
    await wechatLoginByCode('wechat-code', invitation, verification)
    const call = invitation ? post.mock.calls[0] : get.mock.calls[0]
    const config = invitation ? call[2] : call[1]
    expect(config).toEqual(
      expect.objectContaining({
        headers: { 'X-Turnstile-Token': 'single-use-proof' },
        skipAuthRefresh: true,
        disableDuplicate: true,
      })
    )
    expect(
      JSON.stringify(
        invitation ? call[1] : (config as { params: unknown }).params
      )
    ).not.toContain('single-use-proof')
    expect(get.mock.calls.length + post.mock.calls.length).toBe(1)
  }
)

it('sends proof only to independent Passkey begin and never to finish', async () => {
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, data: { flow_token: 'flow' } },
  } as never)
  await beginPasskeyLogin('example.com', undefined, verification)
  await finishPasskeyLogin('flow', { id: 'credential' })
  expect(post.mock.calls[0][2]).toEqual(
    expect.objectContaining({
      headers: { 'X-Turnstile-Token': 'single-use-proof' },
      skipAuthRefresh: true,
    })
  )
  expect(post.mock.calls[1][2]?.headers).toBeUndefined()
})

it('does not replay a consumed human proof after a stale remembered Passkey domain', async () => {
  localStorage.setItem('passkey:last-successful-rp-id', 'removed.example.com')
  const begin = vi
    .fn()
    .mockRejectedValue(
      new AuthOperationError(
        'Passkey domain unavailable',
        'PASSKEY_RP_ID_UNAVAILABLE'
      )
    )
  await expect(
    requestPasskeyAssertion(begin, undefined, { retryStaleHint: false })
  ).rejects.toMatchObject({ code: 'PASSKEY_RP_ID_UNAVAILABLE' })
  expect(begin).toHaveBeenCalledExactlyOnceWith('removed.example.com')
})
