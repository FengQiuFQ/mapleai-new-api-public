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
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
} from '@tanstack/react-router'
import { t } from 'i18next'
import { describe, expect, it } from 'vitest'

import { Route as DashboardRoute } from '@/routes/_authenticated/dashboard/$section'

import {
  DASHBOARD_SECTION_IDS,
  getDashboardSectionNavItems,
} from '../section-registry'

describe('dashboard navigation', () => {
  it('keeps useful analytics and admin user statistics without a flow entry', () => {
    expect(DASHBOARD_SECTION_IDS).toEqual(['overview', 'models', 'users'])
    expect(getDashboardSectionNavItems(t).map((item) => item.url)).toEqual([
      '/dashboard/overview',
      '/dashboard/models',
    ])
    expect(
      getDashboardSectionNavItems(t, { isAdmin: true }).map((item) => item.url)
    ).toEqual(['/dashboard/overview', '/dashboard/models', '/dashboard/users'])
  })

  it.each([
    ['flow', 'models'],
    ['missing', 'overview'],
    ['models', 'models'],
    ['users', 'users'],
  ])('opens %s at the retained %s section', async (section, destination) => {
    const root = createRootRoute()
    const dashboard = createRoute({
      getParentRoute: () => root,
      path: '/dashboard/$section',
      beforeLoad: DashboardRoute.options.beforeLoad as (context: {
        params: { section: string }
      }) => void,
    })
    const history = createMemoryHistory({
      initialEntries: [`/dashboard/${section}`],
    })
    const router = createRouter({
      routeTree: root.addChildren([dashboard]),
      history,
    })

    await router.load()

    expect(router.state.location.pathname).toBe(`/dashboard/${destination}`)
    expect(history.length).toBe(1)
  })
})
