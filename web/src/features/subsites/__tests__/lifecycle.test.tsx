import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  act,
  cleanup,
  fireEvent,
  render,
  renderHook,
  screen,
  waitFor,
} from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { useAuthStore } from '@/stores/auth-store'

import type { SubsiteAction } from '../api'
import { useChannelWrite } from '../channels/use-channel-write'
import { SubsiteActionForm } from '../components/action-form'
import { useSubsiteAction } from '../hooks/use-subsite-action'

const api = vi.hoisted(() => ({
  prepareSubsiteAction: vi.fn(),
  subsiteWrite: vi.fn(),
}))
const verification = vi.hoisted(() => ({
  cancel: vi.fn(),
  requestVerification: vi.fn(),
}))
vi.mock('../api', () => api)
vi.mock('@/features/auth/secure-verification', () => ({
  useSecureVerification: () => ({ ...verification, dialogProps: {} }),
  SecureVerificationDialog: () => null,
}))

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>((done) => {
    resolve = done
  })
  return { promise, resolve }
}
function wrapper({ children }: { children: ReactNode }) {
  return (
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      {children}
    </QueryClientProvider>
  )
}
const action: SubsiteAction = {
  method: 'put',
  path: '/subsite-admin/security',
  body: { secret: 'private-value' },
  authorization: {
    subsite_id: 7,
    action: 'security_update',
    target_id: 0,
    revision: 1,
  },
}
beforeEach(() => {
  api.prepareSubsiteAction.mockResolvedValue({ wire: '{}', digest: 'digest' })
  api.subsiteWrite.mockResolvedValue({})
  verification.requestVerification.mockResolvedValue({ proof_token: 'proof' })
})
afterEach(() => {
  cleanup()
  useAuthStore.getState().auth.reset()
  vi.clearAllMocks()
  vi.unstubAllGlobals()
})

for (const [name, hook] of [
  ['console', useSubsiteAction],
  ['channel', useChannelWrite],
] as const) {
  it(`${name}: retirement cancels the submitted request and allows current work without a stale finally`, async () => {
    const previous = deferred<unknown>()
    const next = deferred<unknown>()
    api.subsiteWrite
      .mockReturnValueOnce(previous.promise)
      .mockReturnValueOnce(next.promise)
    const view = renderHook(() => hook(), { wrapper })
    let first!: Promise<boolean>
    act(() => {
      first = view.result.current.run(action)
    })
    await waitFor(() => expect(api.subsiteWrite).toHaveBeenCalledTimes(1))
    const previousSignal = api.subsiteWrite.mock.calls[0][3] as
      | AbortSignal
      | undefined
    act(() =>
      useAuthStore
        .getState()
        .auth.setUser({ id: 72, role: 1, username: 'next-owner' })
    )
    expect(previousSignal?.aborted).toBe(true)
    expect(view.result.current.busy).toBe(false)
    let second!: Promise<boolean>
    act(() => {
      second = view.result.current.run(action)
    })
    await waitFor(() => expect(api.subsiteWrite).toHaveBeenCalledTimes(2))
    expect(view.result.current.busy).toBe(true)
    await act(async () => {
      previous.resolve({})
      await first
    })
    expect(view.result.current.busy).toBe(true)
    const currentSignal = api.subsiteWrite.mock.calls[1][3] as
      | AbortSignal
      | undefined
    expect(currentSignal?.aborted).toBe(false)
    await act(async () => {
      next.resolve({})
      await second
    })
    expect(view.result.current.busy).toBe(false)
  })

  it(`${name}: late preparation after unmount opens no verification and sends no mutation`, async () => {
    const preparation = deferred<{ wire: string; digest: string }>()
    api.prepareSubsiteAction.mockReturnValueOnce(preparation.promise)
    const view = renderHook(
      () => {
        const { run, busy } = hook()
        return { run, busy }
      },
      { wrapper }
    )
    let pending!: Promise<boolean>
    act(() => {
      pending = view.result.current.run(action)
    })
    view.unmount()
    await act(async () => {
      preparation.resolve({ wire: '{}', digest: 'digest' })
      await pending
    })
    expect(verification.requestVerification).not.toHaveBeenCalled()
    expect(api.subsiteWrite).not.toHaveBeenCalled()
  })
  it(`${name}: changing authentication retires an in-flight verification`, async () => {
    const proof = deferred<{ proof_token: string }>()
    verification.requestVerification.mockReturnValueOnce(proof.promise)
    const view = renderHook(
      () => {
        const { run, busy } = hook()
        return { run, busy }
      },
      { wrapper }
    )
    let pending!: Promise<boolean>
    act(() => {
      pending = view.result.current.run(action)
    })
    await waitFor(() =>
      expect(verification.requestVerification).toHaveBeenCalled()
    )
    act(() =>
      useAuthStore
        .getState()
        .auth.setUser({ id: 42, role: 1, username: 'changed' })
    )
    await act(async () => {
      proof.resolve({ proof_token: 'late-proof' })
      await pending
    })
    expect(api.subsiteWrite).not.toHaveBeenCalled()
    expect(view.result.current.busy).toBe(false)
    expect(verification.cancel).toHaveBeenCalled()
  })
  it(`${name}: changing away and back still retires the original preparation`, async () => {
    const preparation = deferred<{ wire: string; digest: string }>()
    api.prepareSubsiteAction.mockReturnValueOnce(preparation.promise)
    const view = renderHook(
      () => {
        const { run, busy } = hook()
        return { run, busy }
      },
      { wrapper }
    )
    let pending!: Promise<boolean>
    act(() => {
      pending = view.result.current.run(action)
    })
    act(() => {
      useAuthStore
        .getState()
        .auth.setUser({ id: 42, role: 1, username: 'changed' })
      useAuthStore.getState().auth.setUser(null)
    })
    await act(async () => {
      preparation.resolve({ wire: '{}', digest: 'digest' })
      await pending
    })
    expect(verification.requestVerification).not.toHaveBeenCalled()
    expect(api.subsiteWrite).not.toHaveBeenCalled()
  })
}

it.each([true, false])(
  'clears password fields when a form submission settles (%s)',
  async (success) => {
    const close = vi.fn()
    const values: Record<string, string>[] = []
    render(
      <SubsiteActionForm
        action={{
          title: 'Fixture',
          fields: [
            { name: 'secret', label: 'New secret', type: 'password' },
            { name: 'name', label: 'Name' },
          ],
          build: (fields) => {
            values.push(fields)
            return action
          },
        }}
        busy={false}
        onClose={close}
        onSubmit={async () => success}
      />
    )
    fireEvent.change(screen.getByLabelText('New secret'), {
      target: { value: 'private-input' },
    })
    fireEvent.change(screen.getByLabelText('Name'), {
      target: { value: 'keep-draft' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Save changes' }))
    await waitFor(() =>
      expect(screen.getByLabelText('New secret')).toHaveValue('')
    )
    expect(screen.getByLabelText('Name')).toHaveValue('keep-draft')
    expect(values[0].secret).toBe('')
    expect(close).toHaveBeenCalledTimes(success ? 1 : 0)
  }
)
