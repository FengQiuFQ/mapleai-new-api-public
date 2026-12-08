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
import { toast } from 'sonner'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { getSelf } from '@/lib/api'
import { handleServerError } from '@/lib/handle-server-error'

import { redeemTopupCode } from '../api'
import { useRedemption } from './use-redemption'

vi.mock('@/lib/api', () => ({ getSelf: vi.fn() }))
vi.mock('@/lib/handle-server-error', () => ({ handleServerError: vi.fn() }))
vi.mock('../api', () => ({ redeemTopupCode: vi.fn() }))
vi.mock('sonner', () => ({ toast: { success: vi.fn(), error: vi.fn() } }))

describe('redemption committed result', () => {
  beforeEach(() => {
    vi.mocked(redeemTopupCode).mockResolvedValue({ success: true, data: 500 })
    vi.mocked(getSelf).mockResolvedValue({
      success: true,
      data: { quota: 500 },
    })
  })

  it('preserves success when the follow-up profile request fails', async () => {
    const refreshFailure = new Error('profile request failed')
    vi.mocked(getSelf).mockRejectedValueOnce(refreshFailure)
    const hook = renderHook(() => useRedemption())
    let succeeded = false
    await act(async () => {
      succeeded = await hook.result.current.redeemCode('CODE-1')
    })

    expect(succeeded).toBe(true)
    expect(redeemTopupCode).toHaveBeenCalledExactlyOnceWith({ key: 'CODE-1' })
    expect(toast.success).toHaveBeenCalledOnce()
    expect(handleServerError).toHaveBeenCalledExactlyOnceWith(
      refreshFailure,
      'Failed to fetch user information'
    )
    expect(hook.result.current.redeeming).toBe(false)
  })

  it('preserves success when the profile endpoint returns an unsuccessful result', async () => {
    const refreshFailure = { success: false, message: 'profile unavailable' }
    vi.mocked(getSelf).mockResolvedValueOnce(refreshFailure)
    const hook = renderHook(() => useRedemption())
    await act(async () => {
      expect(await hook.result.current.redeemCode('CODE-2')).toBe(true)
    })
    expect(handleServerError).toHaveBeenCalledWith(
      refreshFailure,
      'Failed to fetch user information'
    )
    expect(toast.success).toHaveBeenCalledOnce()
  })

  it('keeps a failed redemption distinct from a committed redemption', async () => {
    const failed = { success: false, message: 'code rejected' }
    vi.mocked(redeemTopupCode).mockResolvedValueOnce(failed)
    const hook = renderHook(() => useRedemption())
    await act(async () => {
      expect(await hook.result.current.redeemCode('CODE-3')).toBe(false)
    })
    expect(getSelf).not.toHaveBeenCalled()
    expect(toast.success).not.toHaveBeenCalled()
    expect(handleServerError).toHaveBeenCalledWith(failed, 'Redemption failed')
  })
})
