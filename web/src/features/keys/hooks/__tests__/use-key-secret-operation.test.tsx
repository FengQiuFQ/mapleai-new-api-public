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
import { act, cleanup, renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'

import { useAuthStore } from '@/stores/auth-store'

import type { ApiKeyFormData, TokenVerificationState } from '../../types'
import { useKeySecretOperation } from '../use-key-secret-operation'

const mocks = vi.hoisted(() => ({
  prepare: vi.fn(),
  perform: vi.fn(),
  verify: vi.fn(),
  cancel: vi.fn(),
  prepareIssuance: vi.fn(),
  issue: vi.fn(),
  preference: vi.fn(),
}))

vi.mock('../../api', () => ({
  prepareTokenSecret: mocks.prepare,
  performTokenSecret: mocks.perform,
  prepareTokenIssuance: mocks.prepareIssuance,
  issueApiKey: mocks.issue,
  setTokenVerification: mocks.preference,
}))
vi.mock(
  '@/features/auth/secure-verification/hooks/use-secure-verification',
  () => ({
    useSecureVerification: () => ({
      requestVerification: mocks.verify,
      cancel: mocks.cancel,
      dialogProps: {},
    }),
  })
)

const operation = {
  scope: 'token.secret.manage',
  context: {
    token_id: 7,
    action: 'seal',
    credential_version: 3,
    digest: 'a'.repeat(64),
  },
}
const proof = { method: 'password', proof_token: 'fixture-proof' }
const issuanceState: TokenVerificationState = {
  mode: 'auto',
  version: 4,
  factors: {
    password: true,
    two_fa: false,
    passkey: false,
    two_fa_locked: false,
  },
  required: true,
  configurable: true,
}
const creation: ApiKeyFormData = {
  name: 'production',
  remain_quota: 0,
  expired_time: -1,
  unlimited_quota: true,
  model_limits_enabled: false,
  model_limits: '',
  allow_ips: '',
  allow_user_quota_query: true,
  group: 'default',
  auto_groups: [],
  cross_group_retry: false,
  request_id: 'fixture-request-id',
}

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>((yes) => {
    resolve = yes
  })
  return { resolve, promise }
}

function signIn(id = 1, sid = 'fixture-session', subsiteID = 0) {
  useAuthStore.getState().auth.setBundle({
    user: { id, username: `fixture-${id}`, role: 1, subsite_id: subsiteID },
    access_token: 'fixture-access-token',
    token_type: 'Bearer',
    access_expires_at: 1000,
    session: {
      sid,
      current: true,
      login_method: 'password',
      ip: '192.0.2.1',
      user_agent: 'fixture',
      created_at: 1,
      last_active_at: 1,
      expires_at: 1000,
    },
  })
}

beforeEach(() => {
  vi.resetAllMocks()
  signIn()
  mocks.prepare.mockResolvedValue({ operation, required_method: 'password' })
  mocks.verify.mockResolvedValue(proof)
  mocks.perform.mockResolvedValue({ saved: true })
  mocks.issue.mockResolvedValue({ id: 19, key: 'fixture-new-key' })
  mocks.preference.mockResolvedValue({ state: issuanceState, changed: true })
})

afterEach(() => {
  cleanup()
  useAuthStore.getState().auth.reset()
})

describe('API key secret operation lifecycle', () => {
  test('prepare and actual action receive the identical frozen JSON body and selected factor', async () => {
    const prepared = deferred<{
      operation: typeof operation
      required_method: string
    }>()
    mocks.prepare.mockReturnValue(prepared.promise)
    const view = renderHook(useKeySecretOperation)
    const payload = {
      version: 1,
      envelope: { ciphertext: 'fixture-encrypted-value' },
    }
    let pending!: ReturnType<typeof view.result.current.run>
    act(() => {
      pending = view.result.current.run(7, 'seal', payload)
    })
    const expectedBody = JSON.stringify(payload)
    payload.envelope.ciphertext = 'changed-after-prepare'

    await act(async () => {
      prepared.resolve({ operation, required_method: 'password' })
      expect(await pending).toEqual({ data: { saved: true } })
    })

    expect(mocks.prepare).toHaveBeenCalledWith(
      7,
      'seal',
      expectedBody,
      expect.any(AbortSignal)
    )
    expect(mocks.verify).toHaveBeenCalledWith({
      ...operation,
      requiredMethod: 'password',
    })
    expect(mocks.perform).toHaveBeenCalledWith(
      7,
      'seal',
      expectedBody,
      proof.proof_token,
      mocks.prepare.mock.calls[0]?.[3]
    )
    expect(view.result.current.busy).toBe(false)
  })

  test('a proof from another factor stops before the actual action', async () => {
    mocks.verify.mockResolvedValue({ ...proof, method: '2fa' })
    const view = renderHook(useKeySecretOperation)

    await act(async () => {
      await expect(view.result.current.run(7, 'read')).rejects.toThrow(
        'Use the verification method selected when this key was sealed'
      )
    })

    expect(mocks.perform).not.toHaveBeenCalled()
    expect(view.result.current.busy).toBe(false)
  })

  test('verification cancellation sends no actual action and releases the busy state', async () => {
    mocks.verify.mockResolvedValue(null)
    const view = renderHook(useKeySecretOperation)

    await act(async () => {
      expect(await view.result.current.run(7, 'read')).toBeNull()
    })

    expect(mocks.perform).not.toHaveBeenCalled()
    expect(view.result.current.busy).toBe(false)
  })

  test.each(['cancel', 'unmount', 'account', 'session', 'tenant'] as const)(
    'late prepare after %s opens no verification and sends no actual action',
    async (change) => {
      const prepared = deferred<{ operation: typeof operation }>()
      mocks.prepare.mockReturnValue(prepared.promise)
      const view = renderHook(useKeySecretOperation)
      let pending!: ReturnType<typeof view.result.current.run>
      act(() => {
        pending = view.result.current.run(7, 'read')
      })
      if (change === 'unmount') view.unmount()
      else {
        act(() => {
          if (change === 'cancel') {
            view.result.current.cancel()
          } else {
            signIn(
              change === 'account' ? 2 : 1,
              change === 'tenant' ? 'fixture-session' : 'next-session',
              change === 'tenant' ? 7 : 0
            )
          }
        })
      }

      await act(async () => {
        prepared.resolve({ operation })
        expect(await pending).toBeNull()
      })

      expect(mocks.prepare.mock.calls[0]?.[3].aborted).toBe(true)
      expect(mocks.verify).not.toHaveBeenCalled()
      expect(mocks.perform).not.toHaveBeenCalled()
    }
  )

  test.each(['cancel', 'unmount', 'account', 'session', 'tenant'] as const)(
    'late proof after %s sends no actual action',
    async (change) => {
      const verified = deferred<typeof proof>()
      mocks.verify.mockReturnValue(verified.promise)
      const view = renderHook(useKeySecretOperation)
      let pending!: ReturnType<typeof view.result.current.run>
      act(() => {
        pending = view.result.current.run(7, 'read')
      })
      await waitFor(() => expect(mocks.verify).toHaveBeenCalledTimes(1))
      if (change === 'unmount') view.unmount()
      else {
        act(() => {
          if (change === 'cancel') {
            view.result.current.cancel()
          } else {
            signIn(
              change === 'account' ? 2 : 1,
              change === 'tenant' ? 'fixture-session' : 'next-session',
              change === 'tenant' ? 7 : 0
            )
          }
        })
      }

      await act(async () => {
        verified.resolve(proof)
        expect(await pending).toBeNull()
      })

      expect(mocks.prepare.mock.calls[0]?.[3].aborted).toBe(true)
      expect(mocks.perform).not.toHaveBeenCalled()
    }
  )

  test('an account switch back still retires the old proof', async () => {
    const verified = deferred<typeof proof>()
    mocks.verify.mockReturnValue(verified.promise)
    const view = renderHook(useKeySecretOperation)
    let pending!: ReturnType<typeof view.result.current.run>
    act(() => {
      pending = view.result.current.run(7, 'read')
    })
    await waitFor(() => expect(mocks.verify).toHaveBeenCalledTimes(1))
    act(() => {
      signIn(2)
      signIn()
    })

    await act(async () => {
      verified.resolve(proof)
      expect(await pending).toBeNull()
    })

    expect(mocks.perform).not.toHaveBeenCalled()
  })

  test('duplicate invocation while verification is pending performs only the original action', async () => {
    const verified = deferred<typeof proof>()
    mocks.verify.mockReturnValue(verified.promise)
    const view = renderHook(useKeySecretOperation)
    let pending!: ReturnType<typeof view.result.current.run>
    act(() => {
      pending = view.result.current.run(7, 'read')
    })
    await waitFor(() => expect(mocks.verify).toHaveBeenCalledTimes(1))

    await act(async () => {
      expect(await view.result.current.run(8, 'delete')).toBeNull()
    })
    await act(async () => {
      verified.resolve(proof)
      await pending
    })

    expect(mocks.prepare).toHaveBeenCalledTimes(1)
    expect(mocks.perform).toHaveBeenCalledTimes(1)
    expect(mocks.perform.mock.calls[0]?.slice(0, 2)).toEqual([7, 'read'])
  })

  test.each([
    ['create', true],
    ['create', false],
    ['rotate', true],
    ['rotate', false],
  ] as const)(
    '%s uses issuance policy and obeys required=%s',
    async (action, required) => {
      const issuanceOperation = {
        scope: 'token.create',
        context: {
          action,
          digest: 'b'.repeat(64),
          preference_version: 4,
          token_ids: action === 'rotate' ? [7] : [],
          credential_versions: action === 'rotate' ? [3] : [],
        },
      }
      mocks.prepareIssuance.mockResolvedValue({
        operation: issuanceOperation,
        state: { ...issuanceState, required },
      })
      const view = renderHook(useKeySecretOperation)
      const payload = { ...creation }
      const expectedBody = action === 'rotate' ? '{}' : JSON.stringify(payload)

      await act(async () => {
        const pending =
          action === 'rotate'
            ? view.result.current.run(7, 'rotate')
            : view.result.current.create(payload)
        payload.name = 'changed after prepare'
        expect(await pending).not.toBeNull()
      })

      expect(mocks.prepare).not.toHaveBeenCalled()
      if (action === 'create') {
        expect(mocks.prepareIssuance).not.toHaveBeenCalled()
        expect(mocks.verify).not.toHaveBeenCalled()
        expect(mocks.issue).toHaveBeenCalledWith(
          expectedBody,
          undefined,
          expect.any(AbortSignal)
        )
        expect(view.result.current.busy).toBe(false)
        return
      }
      expect(mocks.prepareIssuance).toHaveBeenCalledWith(
        action,
        action === 'rotate' ? 7 : 0,
        expectedBody,
        expect.any(AbortSignal)
      )
      if (required) {
        expect(mocks.verify).toHaveBeenCalledWith({
          ...issuanceOperation,
          requiredMethod: undefined,
        })
      } else expect(mocks.verify).not.toHaveBeenCalled()
      const signal = mocks.prepareIssuance.mock.calls[0]?.[3]
      if (action === 'rotate') {
        expect(mocks.perform).toHaveBeenCalledWith(
          7,
          'rotate',
          expectedBody,
          required ? proof.proof_token : undefined,
          signal
        )
      } else {
        expect(mocks.issue).toHaveBeenCalledWith(
          expectedBody,
          required ? proof.proof_token : undefined,
          signal
        )
      }
      expect(view.result.current.busy).toBe(false)
    }
  )

  test.each(['create', 'rotate'] as const)(
    'account changes after optional-proof %s prepare still prevent issuance',
    async (action) => {
      const prepared = deferred<{
        operation: typeof operation
        state: TokenVerificationState
      }>()
      mocks.prepareIssuance.mockReturnValue(prepared.promise)
      const issued = deferred<{ id: number; key: string }>()
      if (action === 'create') mocks.issue.mockReturnValue(issued.promise)
      const view = renderHook(useKeySecretOperation)
      let pending!: Promise<unknown>
      act(() => {
        pending =
          action === 'create'
            ? view.result.current.create(creation)
            : view.result.current.run(7, 'rotate')
      })
      act(() => {
        signIn(2)
      })

      await act(async () => {
        prepared.resolve({
          operation,
          state: { ...issuanceState, required: false },
        })
        issued.resolve({ id: 1, key: 'fixture-created-key' })
        expect(await pending).toBeNull()
      })

      expect(mocks.verify).not.toHaveBeenCalled()
      if (action === 'create') expect(mocks.issue).toHaveBeenCalledTimes(1)
      else expect(mocks.issue).not.toHaveBeenCalled()
      expect(mocks.perform).not.toHaveBeenCalled()
      const signal =
        action === 'create'
          ? mocks.issue.mock.calls[0]?.[2]
          : mocks.prepareIssuance.mock.calls[0]?.[3]
      expect(signal.aborted).toBe(true)
    }
  )

  test.each([
    ['on', 'off', true],
    ['on', 'auto', true],
    ['auto', 'off', true],
    ['off', 'auto', false],
    ['auto', 'on', false],
    ['on', 'on', false],
  ] as const)(
    'preference %s to %s requires proof=%s and binds the version',
    async (previous, next, required) => {
      const view = renderHook(useKeySecretOperation)
      await act(async () => {
        expect(
          await view.result.current.changePreference(
            { ...issuanceState, mode: previous },
            next
          )
        ).not.toBeNull()
      })

      const payload = { mode: next, expected_version: issuanceState.version }
      if (required) {
        expect(mocks.verify).toHaveBeenCalledWith({
          scope: 'token.create.preference',
          context: payload,
          requiredMethod: undefined,
        })
      } else expect(mocks.verify).not.toHaveBeenCalled()
      expect(mocks.preference).toHaveBeenCalledWith(
        payload,
        required ? proof.proof_token : undefined,
        expect.any(AbortSignal)
      )
    }
  )

  test('cancelled preference verification never updates the server preference', async () => {
    mocks.verify.mockResolvedValue(null)
    const view = renderHook(useKeySecretOperation)

    await act(async () => {
      expect(
        await view.result.current.changePreference(
          { ...issuanceState, mode: 'on' },
          'off'
        )
      ).toBeNull()
    })

    expect(mocks.preference).not.toHaveBeenCalled()
    expect(view.result.current.busy).toBe(false)
  })

  test('a failed actual action is reported once and a later explicit action can proceed', async () => {
    mocks.perform.mockRejectedValueOnce(new Error('fixture action failed'))
    const view = renderHook(useKeySecretOperation)

    await act(async () => {
      await expect(view.result.current.run(7, 'read')).rejects.toThrow(
        'fixture action failed'
      )
    })
    expect(mocks.perform).toHaveBeenCalledTimes(1)
    expect(view.result.current.busy).toBe(false)

    await act(async () => {
      expect(await view.result.current.run(7, 'read')).not.toBeNull()
    })
    expect(mocks.perform).toHaveBeenCalledTimes(2)
  })

  test('a session change retires an already submitted late result without replaying the action', async () => {
    const actual = deferred<{ saved: boolean }>()
    mocks.perform.mockReturnValue(actual.promise)
    const view = renderHook(useKeySecretOperation)
    let pending!: ReturnType<typeof view.result.current.run>
    act(() => {
      pending = view.result.current.run(7, 'delete')
    })
    await waitFor(() => expect(mocks.perform).toHaveBeenCalledTimes(1))
    act(() => {
      signIn(1, 'new-session')
    })

    await act(async () => {
      actual.resolve({ saved: true })
      expect(await pending).toBeNull()
    })

    expect(mocks.perform.mock.calls[0]?.[4].aborted).toBe(true)
    expect(mocks.perform).toHaveBeenCalledTimes(1)
    expect(view.result.current.busy).toBe(false)
  })
})
