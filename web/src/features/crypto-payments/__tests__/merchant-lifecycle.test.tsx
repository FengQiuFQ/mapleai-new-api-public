import { act, renderHook, waitFor } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'

import { useAuthStore } from '@/stores/auth-store'

import { useMerchantOperation } from '../use-merchant-operation'

const mocks = vi.hoisted(() => ({
  prepare: vi.fn(),
  perform: vi.fn(),
  verify: vi.fn(),
  cancel: vi.fn(),
}))
vi.mock('../api', () => ({
  prepareCryptoMerchantOperation: mocks.prepare,
  performCryptoMerchantOperation: mocks.perform,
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
  scope: 'crypto.merchant.manage',
  context: { action: 'configure', order_id: '', digest: 'a'.repeat(64) },
}
function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>((yes) => {
    resolve = yes
  })
  return { promise, resolve }
}
afterEach(() => {
  vi.resetAllMocks()
  useAuthStore.getState().auth.reset()
})

it.each(['unmount', 'account', 'role', 'subsite'] as const)(
  'retires a late prepare after %s without opening verification',
  async (kind) => {
    useAuthStore
      .getState()
      .auth.setUser({ id: 1, username: 'first', role: 100 })
    const gate = deferred<typeof operation>()
    mocks.prepare.mockReturnValue(gate.promise)
    const view = renderHook(useMerchantOperation)
    let result!: ReturnType<typeof view.result.current.run>
    act(() => {
      result = view.result.current.run('configure', '', {
        secret: 'fixture-secret',
      })
    })
    if (kind === 'unmount') view.unmount()
    else {
      act(() =>
        useAuthStore
          .getState()
          .auth.setUser({
            id: kind === 'account' ? 2 : 1,
            username: 'next',
            role: kind === 'role' ? 10 : 100,
            subsite_id: kind === 'subsite' ? 7 : 0,
          })
      )
    }
    await act(async () => {
      gate.resolve(operation)
      await result
    })
    expect(mocks.verify).not.toHaveBeenCalled()
    expect(mocks.perform).not.toHaveBeenCalled()
    expect(mocks.prepare.mock.calls[0]?.[3].aborted).toBe(true)
  }
)

it('retires a late proof when the account changes, including a switch back', async () => {
  const gate = deferred<{ proof_token: string }>()
  mocks.prepare.mockResolvedValue(operation)
  mocks.verify.mockReturnValue(gate.promise)
  const view = renderHook(useMerchantOperation)
  let result!: ReturnType<typeof view.result.current.run>
  act(() => {
    result = view.result.current.run('retry', '1'.repeat(32), {})
  })
  await waitFor(() => expect(mocks.verify).toHaveBeenCalledTimes(1))
  act(() => {
    useAuthStore.getState().auth.setUser({ id: 2, username: 'next', role: 100 })
    useAuthStore.getState().auth.reset()
  })
  await act(async () => {
    gate.resolve({ proof_token: 'stale' })
    await result
  })
  expect(mocks.perform).not.toHaveBeenCalled()
})

it('cancels without submitting when verification returns no proof', async () => {
  mocks.prepare.mockResolvedValue(operation)
  mocks.verify.mockResolvedValue(null)
  const view = renderHook(useMerchantOperation)
  await act(async () => {
    expect(
      await view.result.current.run('retry', '1'.repeat(32), {})
    ).toBeNull()
  })
  expect(mocks.perform).not.toHaveBeenCalled()
  expect(view.result.current.busy).toBe(false)
})
