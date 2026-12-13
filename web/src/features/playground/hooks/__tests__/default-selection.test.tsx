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
import { act, renderHook, waitFor } from '@testing-library/react'
import type { PropsWithChildren } from 'react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { useAuthStore } from '@/stores/auth-store'

import { getUserGroups, getUserModels } from '../../api'
import { usePlaygroundOptions } from '../use-playground-options'
import { usePlaygroundState } from '../use-playground-state'

vi.mock('../../api', () => ({ getUserGroups: vi.fn(), getUserModels: vi.fn() }))

beforeEach(() => {
  localStorage.clear()
  useAuthStore.getState().auth.setUser({ id: 1, username: 'A', role: 1 })
})

afterEach(() => {
  vi.resetAllMocks()
  useAuthStore.getState().auth.reset()
  localStorage.clear()
})

test('a new chat and resetting its settings select the highest returned GPT even when the legacy default remains available', async () => {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  vi.mocked(getUserGroups).mockResolvedValue([
    { value: 'default', label: 'Default', ratio: 1, desc: '' },
  ])
  vi.mocked(getUserModels).mockResolvedValue(
    ['gpt-4o', 'gpt-6.2-sol', 'gpt-6.3-astra'].map((value) => ({
      value,
      label: value,
    }))
  )
  const hook = renderHook(
    () => {
      const state = usePlaygroundState()
      usePlaygroundOptions({
        currentGroup: state.config.group,
        currentModel: state.config.model,
        setModels: state.setModels,
        setGroups: state.setGroups,
        updateConfig: state.updateConfig,
      })
      return state
    },
    {
      wrapper: (props: PropsWithChildren) => (
        <QueryClientProvider client={client}>
          {props.children}
        </QueryClientProvider>
      ),
    }
  )
  await waitFor(() =>
    expect(hook.result.current.config.model).toBe('gpt-6.3-astra')
  )
  act(() => hook.result.current.updateConfig('model', 'gpt-4o'))
  expect(hook.result.current.config.model).toBe('gpt-4o')
  act(() => hook.result.current.resetConfig())
  await waitFor(() =>
    expect(hook.result.current.config.model).toBe('gpt-6.3-astra')
  )
  hook.unmount()
  client.clear()
})

test('auto routing selects the newest returned model and preserves a manual available choice after refresh', async () => {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const models = ['gpt-6.1-sol', 'gpt-6.2-sol', 'gpt-6.3-astra'].map(
    (value) => ({ value, label: value })
  )
  vi.mocked(getUserGroups).mockResolvedValue([
    { value: 'auto', label: 'Auto', ratio: 1, desc: '' },
  ])
  vi.mocked(getUserModels).mockResolvedValue([
    { value: 'codex-auto-review', label: 'codex-auto-review' },
    ...models,
  ])
  const updateConfig = vi.fn()
  const setModels = vi.fn()
  const setGroups = vi.fn()
  const hook = renderHook(
    ({ currentModel }) =>
      usePlaygroundOptions({
        currentGroup: 'auto',
        currentModel,
        setModels,
        setGroups,
        updateConfig,
      }),
    {
      initialProps: { currentModel: 'codex-auto-review' },
      wrapper: (props: PropsWithChildren) => (
        <QueryClientProvider client={client}>
          {props.children}
        </QueryClientProvider>
      ),
    }
  )
  await waitFor(() =>
    expect(updateConfig).toHaveBeenCalledWith('model', 'gpt-6.3-astra')
  )
  expect(setModels).toHaveBeenCalledWith(models)

  updateConfig.mockClear()
  hook.rerender({ currentModel: 'gpt-6.1-sol' })
  await client.invalidateQueries({ queryKey: ['playground-models', 'auto'] })
  await waitFor(() => expect(client.isFetching()).toBe(0))
  expect(updateConfig).not.toHaveBeenCalled()
  hook.unmount()
  client.clear()
})
