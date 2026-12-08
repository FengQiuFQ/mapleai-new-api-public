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
import { act, renderHook } from '@testing-library/react'
import { useState } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { clearUserDialogDrafts } from '@/lib/dialog-draft-storage'
import { useAuthStore } from '@/stores/auth-store'

import { useDialogDraft } from '../use-dialog-draft'

const empty = { name: '', count: 1, password: '' }
const draftKey = 'maple:dialog-draft:v1:1:0::example'

beforeEach(() => {
  sessionStorage.clear()
  useAuthStore.getState().auth.setUser({ id: 1, username: 'one', role: 1 })
})
afterEach(() => {
  vi.restoreAllMocks()
  useAuthStore.getState().auth.reset()
  sessionStorage.clear()
})

function setup(signature = 'v1') {
  return renderHook(
    ({ open, revision }) => {
      const [values, setValues] = useState(empty)
      const draft = useDialogDraft({
        key: 'example',
        open,
        values,
        fields: ['name', 'count'],
        signature: revision,
        onRestore: (saved) =>
          setValues((previous) => ({ ...previous, ...saved })),
      })
      return { ...draft, values, setValues }
    },
    { initialProps: { open: true, revision: signature } }
  )
}

describe('dialog drafts', () => {
  it('restores an accidental close while leaving credentials out of storage', () => {
    const { result, rerender } = setup()
    act(() =>
      result.current.setValues({
        name: 'Batch',
        count: 37,
        password: 'secret-value',
      })
    )
    rerender({ open: false, revision: 'v1' })
    expect(sessionStorage.getItem(draftKey)).toBe(
      JSON.stringify({ signature: 'v1', fields: { name: 'Batch', count: 37 } })
    )
    act(() => result.current.setValues(empty))
    rerender({ open: true, revision: 'v1' })
    expect(result.current.values).toEqual({
      name: 'Batch',
      count: 37,
      password: '',
    })
    expect(result.current.restored).toBe(true)
  })

  it('clears a successfully submitted form without saving its subsequent reset', () => {
    const { result, rerender } = setup()
    act(() => result.current.setValues({ ...empty, name: 'Submitted' }))
    act(() => {
      result.current.markSubmitted()
      result.current.setValues(empty)
    })
    rerender({ open: false, revision: 'v1' })
    rerender({ open: true, revision: 'v1' })
    expect(sessionStorage.getItem(draftKey)).toBeNull()
    expect(result.current.restored).toBe(false)
  })

  it('discards a restored draft, ignores the reset, and permits later real typing', async () => {
    sessionStorage.setItem(
      draftKey,
      JSON.stringify({ signature: 'v1', fields: { name: 'Old', count: 4 } })
    )
    const { result, rerender } = setup()
    await act(async () => {
      result.current.discard(empty)
      result.current.setValues(empty)
    })
    rerender({ open: false, revision: 'v1' })
    expect(sessionStorage.getItem(draftKey)).toBeNull()
    rerender({ open: true, revision: 'v1' })
    act(() => result.current.setValues({ ...empty, name: 'New' }))
    rerender({ open: false, revision: 'v1' })
    expect(sessionStorage.getItem(draftKey)).toContain('New')
  })

  it('drops an outdated object revision instead of overwriting freshly loaded values', () => {
    sessionStorage.setItem(
      draftKey,
      JSON.stringify({ signature: 'v1', fields: { name: 'Old', count: 4 } })
    )
    const { result } = setup('v2')
    expect(result.current.values).toEqual(empty)
    expect(result.current.restored).toBe(false)
    expect(sessionStorage.getItem(draftKey)).toBeNull()
  })

  it('reads only the whitelist even if a stored payload contains extra fields', () => {
    sessionStorage.setItem(
      draftKey,
      JSON.stringify({
        signature: 'v1',
        fields: { name: 'Saved', count: 4, password: 'injected' },
      })
    )
    const { result } = setup()
    expect(result.current.values).toEqual({
      name: 'Saved',
      count: 4,
      password: '',
    })
  })

  it("does not persist without a user and never restores another user's draft", () => {
    sessionStorage.setItem(
      draftKey,
      JSON.stringify({ signature: 'v1', fields: { name: 'Private', count: 4 } })
    )
    useAuthStore.getState().auth.setUser({ id: 2, username: 'two', role: 1 })
    const { result, rerender } = setup()
    expect(result.current.values).toEqual(empty)
    act(() => useAuthStore.getState().auth.reset())
    act(() => result.current.setValues({ ...empty, name: 'Anonymous' }))
    rerender({ open: false, revision: 'v1' })
    expect(
      [...Array(sessionStorage.length)].map((_, index) =>
        sessionStorage.key(index)
      )
    ).not.toContain('maple:dialog-draft:v1:undefined:example')
  })

  it('degrades quietly when storage is unavailable', () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('blocked')
    })
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('blocked')
    })
    const { result, rerender } = setup()
    act(() => result.current.setValues({ ...empty, name: 'Typed' }))
    expect(() => rerender({ open: false, revision: 'v1' })).not.toThrow()
    expect(result.current.values.name).toBe('Typed')
  })

  it("sign-out cleanup removes only the specified user's drafts", () => {
    sessionStorage.setItem(draftKey, '{}')
    sessionStorage.setItem('maple:dialog-draft:v1:2:example', '{}')
    sessionStorage.setItem('other-feature', 'keep')
    clearUserDialogDrafts(1)
    expect(sessionStorage.getItem(draftKey)).toBeNull()
    expect(sessionStorage.getItem('maple:dialog-draft:v1:2:example')).toBe('{}')
    expect(sessionStorage.getItem('other-feature')).toBe('keep')
  })

  it('flushes the latest keystroke before a user-confirmed page refresh', () => {
    const { result } = setup()
    act(() => result.current.setValues({ ...empty, name: 'Last character' }))
    expect(sessionStorage.getItem(draftKey)).toBeNull()
    act(() => window.dispatchEvent(new Event('maple:before-reload')))
    expect(sessionStorage.getItem(draftKey)).toContain('Last character')
  })

  it('saves the latest input when the open form unmounts before its debounce', () => {
    const { result, unmount } = setup()
    act(() => result.current.setValues({ ...empty, name: 'Fast close' }))
    expect(sessionStorage.getItem(draftKey)).toBeNull()
    unmount()
    expect(sessionStorage.getItem(draftKey)).toContain('Fast close')
    expect(setup().result.current.values.name).toBe('Fast close')
  })

  it('does not recreate signed-out drafts during form teardown', () => {
    const { result, unmount } = setup()
    act(() => result.current.setValues({ ...empty, name: 'Private' }))
    act(() => useAuthStore.getState().auth.reset())
    unmount()
    expect(sessionStorage.getItem(draftKey)).toBeNull()
  })

  it('keeps an immediate discard clear when its form unmounts', () => {
    const { result, unmount } = setup()
    act(() => result.current.setValues({ ...empty, name: 'Discarded' }))
    act(() => {
      result.current.discard(empty)
      unmount()
    })
    expect(sessionStorage.getItem(draftKey)).toBeNull()
  })

  it('removes an older saved draft after returning to the original values', () => {
    const { result } = setup()
    act(() => result.current.setValues({ ...empty, name: 'Temporary' }))
    act(() => window.dispatchEvent(new Event('maple:before-reload')))
    expect(sessionStorage.getItem(draftKey)).toContain('Temporary')
    act(() => result.current.setValues(empty))
    act(() => window.dispatchEvent(new Event('maple:before-reload')))
    expect(sessionStorage.getItem(draftKey)).toBeNull()
  })
})

it.each(['tenant', 'session'] as const)(
  'does not restore a draft after a same-user %s change',
  (change) => {
    const { result, rerender } = setup()
    act(() => result.current.setValues({ ...empty, name: 'Private scope' }))
    rerender({ open: false, revision: 'v1' })
    expect(sessionStorage.getItem(draftKey)).toContain('Private scope')
    act(() => {
      result.current.setValues(empty)
      useAuthStore.getState().auth.setBundle({
        user: {
          id: 1,
          username: 'one',
          role: 1,
          subsite_id: change === 'tenant' ? 7 : 0,
        },
        access_token: 'fixture-access',
        token_type: 'Bearer',
        access_expires_at: 4_000_000_000,
        session: {
          sid: change === 'session' ? 'next' : '',
          current: true,
          login_method: 'password',
          ip: '',
          user_agent: '',
          created_at: 1,
          last_active_at: 1,
          expires_at: 4_000_000_000,
        },
      })
    })
    rerender({ open: true, revision: 'v1' })
    expect(result.current.values).toEqual(empty)
    expect(result.current.restored).toBe(false)
  }
)
