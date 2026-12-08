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
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18n from 'i18next'
import { afterEach, beforeAll, describe, expect, it } from 'vitest'

import { SidebarProvider } from '@/components/ui/sidebar'
import { ThemeProvider } from '@/context/theme-provider'
import zhCN from '@/i18n/locales/zh.json'
import { useAuthStore } from '@/stores/auth-store'

import { ProfileDropdown } from '../profile-dropdown'

beforeAll(() => {
  i18n.addResourceBundle('zhCN', 'translation', zhCN.translation, true, true)
})

afterEach(async () => {
  cleanup()
  await i18n.changeLanguage('en')
  useAuthStore.setState(useAuthStore.getInitialState(), true)
})

async function openMenu() {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'alice', display_name: 'Alice', role: 1 })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const root = createRootRoute({
    component: () => (
      <ThemeProvider>
        <SidebarProvider>
          <ProfileDropdown variant='sidebar' />
        </SidebarProvider>
      </ThemeProvider>
    ),
  })
  const router = createRouter({
    routeTree: root,
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  await router.load()
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  const user = userEvent.setup()
  await user.click(
    await screen.findByRole('button', { name: /Account menu|账户菜单/ })
  )
}

describe('sidebar account menu', () => {
  it('in English the language entry is just Language', async () => {
    await openMenu()

    expect(
      await screen.findByRole('menuitem', { name: 'Language' })
    ).toBeVisible()
  })

  it('in another language the entry keeps the English word beside it', async () => {
    await i18n.changeLanguage('zhCN')
    await openMenu()

    expect(
      await screen.findByRole('menuitem', { name: '语言 / Language' })
    ).toBeVisible()
  })
})
