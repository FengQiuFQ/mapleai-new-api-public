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
import { beforeEach, expect, it, vi } from 'vitest'

import { sendEmailVerification } from '@/features/auth/api'

import { useEmailVerification } from '../use-email-verification'

vi.mock('@/features/auth/api', () => ({ sendEmailVerification: vi.fn() }))
vi.mock('@/lib/handle-server-error', () => ({ handleServerError: vi.fn() }))

beforeEach(() => {
  vi.spyOn(toast, 'success').mockReturnValue('email-sent')
})

it('adds a spam-folder reminder only after the verification email is sent', async () => {
  vi.mocked(sendEmailVerification).mockResolvedValue({
    success: true,
    message: '',
  })
  const { result } = renderHook(() => useEmailVerification())
  expect(toast.success).not.toHaveBeenCalled()

  await act(async () => {
    expect(await result.current.sendCode('member@example.com')).toBe(true)
  })

  expect(toast.success).toHaveBeenCalledWith('Verification email sent', {
    description: 'If you do not see the email, please check your spam folder.',
  })
  expect(result.current.isActive).toBe(true)
})

it('does not show a sent message or start the countdown when delivery fails', async () => {
  vi.mocked(sendEmailVerification).mockResolvedValue({
    success: false,
    message: 'Delivery failed',
  })
  const { result } = renderHook(() => useEmailVerification())

  await act(async () => {
    expect(await result.current.sendCode('member@example.com')).toBe(false)
  })

  expect(toast.success).not.toHaveBeenCalled()
  expect(result.current.isActive).toBe(false)
})
