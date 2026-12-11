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
import { act, cleanup, renderHook, waitFor } from '@testing-library/react'
import type { PropsWithChildren } from 'react'
import { afterEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { usePricingData } from '../hooks/use-pricing-data'

afterEach(() => {
  cleanup()
  useAuthStore.getState().auth.reset()
  vi.restoreAllMocks()
})

test('switches to the API key group directory on sign-in and keeps missing routes unlabeled', async () => {
  const group = { desc: '', ratio: 1 }
  const get = vi.spyOn(api, 'get').mockImplementation(async (path) => {
    if (path === '/api/user/groups') {
      return {
        data: {
          success: true,
          data: { default: { ...group, label: 'Public' } },
        },
      }
    }
    if (path === '/api/user/self/groups') {
      return {
        data: {
          success: true,
          data: { default: { ...group, label: 'Member' } },
        },
      }
    }
    return { data: { success: true, data: [] } }
  })
  const client = new QueryClient()
  const { result, unmount } = renderHook(() => usePricingData(), {
    wrapper: ({ children }: PropsWithChildren) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    ),
  })

  await waitFor(() => expect(result.current.groupLabels.default).toBe('Public'))
  expect(get).not.toHaveBeenCalledWith('/api/user/self/groups')
  expect(result.current.groupLabels['__proto__'] || '__proto__').toBe(
    '__proto__'
  )

  act(() =>
    useAuthStore.getState().auth.setUser({ id: 2, username: 'member', role: 1 })
  )
  await waitFor(() => expect(result.current.groupLabels.default).toBe('Member'))
  expect(get).toHaveBeenCalledWith('/api/user/self/groups')

  unmount()
  client.clear()
})
