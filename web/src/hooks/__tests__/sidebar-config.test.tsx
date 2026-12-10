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
import {
  act,
  cleanup,
  render,
  renderHook,
  screen,
  waitFor,
} from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { resolveSidebarView } from '@/components/layout/lib/sidebar-view-registry'
import { checkIsActive } from '@/components/layout/lib/url-utils'
import type { NavGroup, NavItem } from '@/components/layout/types'
import { invalidateModelPricing } from '@/features/model-pricing/api'
import {
  parseSidebarModulesAdmin,
  serializeSidebarModulesAdmin,
} from '@/features/system-settings/maintenance/config'
import {
  MODEL_PRICING_ISSUES_QUERY_KEY,
  type ModelPricingIssue,
} from '@/features/system-settings/models/pricing-issues'
import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { useSidebarConfig } from '../use-sidebar-config'
import { useSidebarData } from '../use-sidebar-data'
import { useSidebarView } from '../use-sidebar-view'

beforeEach(() => {
  vi.stubGlobal('localStorage', {
    getItem: () => null,
    setItem: () => undefined,
    removeItem: () => undefined,
  })
})

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  useAuthStore.getState().auth.reset()
})

function sidebarFor(admin?: object, user?: object, canConfigure = true) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  client.setQueryData(['status'], {
    SidebarModulesAdmin: admin ? JSON.stringify(admin) : '',
  })
  useAuthStore.getState().auth.setUser({
    id: 1,
    username: 'alice',
    role: 1,
    permissions: { sidebar_settings: canConfigure },
    sidebar_modules: user ? JSON.stringify(user) : '',
  })
  function Wrapper(props: { children: ReactNode }) {
    return (
      <QueryClientProvider client={client}>
        {props.children}
      </QueryClientProvider>
    )
  }
  const result = renderHook(
    () => useSidebarConfig(useSidebarData().navGroups),
    { wrapper: Wrapper }
  )
  return result
}

/** Every link the sidebar shows, with the ones inside a submenu. */
function visibleLinks(groups: NavGroup[]): NavItem[] {
  return groups
    .flatMap((group) => group.items)
    .flatMap((item) => item.items ?? [item])
}

function visibleTitles(groups: NavGroup[]): string[] {
  return visibleLinks(groups).map((item) => item.title)
}

describe('account sidebar entries', () => {
  it('Profile is followed by Security records, with security settings inside Profile', () => {
    const { result } = sidebarFor(
      { personal: { enabled: true, personal: true, topup: true } },
      { personal: { enabled: true, personal: true } }
    )
    const titles = visibleTitles(result.current)
    expect(titles[titles.indexOf('Profile') + 1]).toBe('Security records')
    expect(titles).not.toContain('Security & Access')
    expect(titles).toContain('Online top-up')
    expect(titles).toContain('API Keys')
  })

  it('Referral rewards opens its own page and hides with the wallet', () => {
    const shown = sidebarFor()
    const referral = visibleLinks(shown.result.current).find(
      (item) => item.title === 'Referral rewards'
    )
    expect(referral?.url).toBe('/referral')
    shown.unmount()

    const hidden = sidebarFor({ personal: { enabled: true, topup: false } })
    expect(visibleTitles(hidden.result.current)).not.toContain(
      'Referral rewards'
    )
  })
})

describe('audit log sidebar entry', () => {
  it('legacy settings expose the operational modules with independent admin toggles', () => {
    const config = parseSidebarModulesAdmin(
      '{"admin":{"enabled":true,"channel":true}}'
    )
    expect(config.admin).toMatchObject({
      subsites: true,
      operations: true,
      backups: true,
    })
    config.admin.operations = false
    const { result } = sidebarFor(config)
    const titles = visibleTitles(result.current)
    expect(titles).toContain('Subsite management')
    expect(titles).toContain('Backups')
    expect(titles).toContain('Application releases')
    expect(titles).not.toContain('Operations center')
  })

  it('tenant users have no main-site ownership or platform operations links', () => {
    const { result } = sidebarFor()
    expect(visibleTitles(result.current)).toContain('Subsites')
    act(() =>
      useAuthStore.getState().auth.setUser({
        id: 2,
        username: 'tenant',
        role: ROLE.SUPER_ADMIN,
        subsite_id: 9,
      })
    )
    const titles = visibleTitles(result.current)
    expect(titles).not.toContain('Subsites')
    expect(titles).not.toContain('Subsite management')
    expect(titles).not.toContain('Operations center')
    expect(titles).not.toContain('Backups')
    expect(titles).not.toContain('Application releases')
  })

  it('admin settings default Audit Logs to visible and preserve its independent toggle when saved', () => {
    const config = parseSidebarModulesAdmin(
      '{"console":{"enabled":true,"log":true}}'
    )
    expect(config.console.audit).toBe(true)
    config.console.audit = false
    const saved = parseSidebarModulesAdmin(serializeSidebarModulesAdmin(config))
    const { result } = sidebarFor(saved)
    const titles = visibleTitles(result.current)
    expect(titles).not.toContain('Security records')
    expect(titles).toContain('Dashboard')
  })

  it('legacy configurations show a separate Security records link that is the only one selected on its page', () => {
    const { result } = sidebarFor(
      { console: { enabled: true, log: true } },
      { console: { enabled: true, log: true } }
    )
    const links = visibleLinks(result.current)
    expect(
      links.find((item) => item.title === 'Security records')
    ).toMatchObject({ url: '/usage-logs/audit' })
    const selected = links.filter((item) =>
      checkIsActive('/usage-logs/audit', item)
    )
    expect(selected.map((item) => item.title)).toEqual(['Security records'])
  })

  it.each([
    [{ console: { enabled: true, audit: false } }, undefined],
    [{ console: { enabled: false } }, { console: { audit: true } }],
    [undefined, { console: { enabled: true, audit: false } }],
    [undefined, { console: { enabled: false } }],
  ])(
    'admin and personal visibility rules can hide Security records (%j, %j)',
    (admin, user) => {
      const { result } = sidebarFor(admin, user)
      expect(visibleTitles(result.current)).not.toContain('Security records')
    }
  )

  it('hiding Usage Logs does not hide the independently configured Security records entry', () => {
    const { result } = sidebarFor({ console: { enabled: true, log: false } })
    expect(visibleTitles(result.current)).toContain('Security records')
  })
})

describe('sidebar entries inside a submenu', () => {
  it('task and drawing flags do not add a Task Logs sidebar entry', () => {
    const { result } = sidebarFor({
      console: { enabled: true, task: true, midjourney: true, log: true },
    })
    const links = visibleLinks(result.current)
    expect(links.map((item) => item.title)).not.toContain('Task Logs')
    expect(links.map((item) => item.url)).not.toContain('/usage-logs/task')
    expect(links.map((item) => item.url)).not.toContain('/usage-logs/drawing')
    expect(visibleTitles(result.current)).toContain('Security records')
    expect(visibleTitles(result.current)).toContain('All clients')
  })

  it('the account group disappears once every page in it is disabled', () => {
    const { result } = sidebarFor({
      console: { enabled: true, audit: false },
      personal: { enabled: false },
    })
    const groups = result.current.map((group) => group.id)
    expect(groups).not.toContain('account')
    expect(groups).not.toContain('billing')
  })

  it.each([
    '/wallet',
    '/profile',
    '/security',
    '/usage-logs/audit',
    '/usage-logs/common',
    '/dashboard/overview',
  ])('%s keeps the root sidebar', (path) => {
    expect(resolveSidebarView(path)).toBeNull()
  })

  it.each([
    ['/wallet?section=topup', 'Online top-up'],
    ['/wallet?section=redeem', 'Redeem a code'],
    ['/wallet?section=billing', 'Billing history'],
    ['/referral', 'Referral rewards'],
  ])('only the entry for %s is selected', (href, title) => {
    const { result } = sidebarFor()
    const selected = visibleLinks(result.current).filter((item) =>
      checkIsActive(href, item)
    )
    expect(selected.map((item) => item.title)).toEqual([title])
  })

  it('Playground and Chat are not offered in the sidebar', () => {
    const { result } = sidebarFor()
    const links = visibleLinks(result.current)
    expect(links.map((item) => item.url)).not.toContain('/playground')
    expect(links.some((item) => item.type === 'chat-presets')).toBe(false)
  })
})

describe('model pricing badge', () => {
  function issue(modelName: string, pluginKey: string): ModelPricingIssue {
    return {
      model_name: modelName,
      plugin_key: pluginKey,
      plugin_name: pluginKey,
      reason: 'unconfigured',
    }
  }

  /** Lists the sidebar entries of the current view that carry a badge. */
  function BadgedEntries() {
    const { navGroups } = useSidebarView()
    const entries = navGroups
      .flatMap((group) => group.items)
      .flatMap((item) => [item, ...(item.items ?? [])])
      .filter((item) => item.badge)
    return (
      <ul aria-label='Badged entries'>
        {entries.map((item) => (
          <li key={item.title}>{`${item.title}: ${item.badge}`}</li>
        ))}
      </ul>
    )
  }

  async function renderSidebar(
    path: string,
    role: number,
    issues: () => ModelPricingIssue[]
  ) {
    const get = vi.spyOn(api, 'get').mockImplementation(async (url) => ({
      data: {
        success: true,
        data: url === '/api/option/model_pricing/issues' ? issues() : {},
      },
    }))
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    client.setQueryData(['status'], { SidebarModulesAdmin: '' })
    useAuthStore.getState().auth.setUser({ id: 1, username: 'root', role })
    const router = createRouter({
      routeTree: createRootRoute({ component: BadgedEntries }),
      history: createMemoryHistory({ initialEntries: [path] }),
    })
    await router.load()
    render(
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    )
    return { client, get }
  }

  function badgedEntries() {
    return screen
      .getByRole('list', { name: 'Badged entries' })
      .querySelectorAll('li')
  }

  it('counts each task model once on the System Settings entry of the main sidebar', async () => {
    await renderSidebar('/dashboard/overview', ROLE.SUPER_ADMIN, () => [
      issue('kling-v3', 'kling'),
      issue('shared-video', 'alpha'),
      issue('shared-video', 'beta'),
    ])

    expect(await screen.findByText('System Settings: 2')).toBeInTheDocument()
    expect(badgedEntries()).toHaveLength(1)
  })

  it('inside System Settings shows the count on Billing & Payment and Model Pricing', async () => {
    await renderSidebar('/system-settings/site', ROLE.SUPER_ADMIN, () => [
      issue('kling-v3', 'kling'),
    ])

    expect(await screen.findByText('Model Pricing: 1')).toBeInTheDocument()
    expect(screen.getByText('Billing & Payment: 1')).toBeInTheDocument()
    expect(badgedEntries()).toHaveLength(2)
  })

  it('follows plugin changes and saved prices without a page reload', async () => {
    let issues = [issue('kling-v3', 'kling')]
    const { client } = await renderSidebar(
      '/dashboard/overview',
      ROLE.SUPER_ADMIN,
      () => issues
    )
    await screen.findByText('System Settings: 1')

    // A plugin action refreshes the count it may have changed.
    issues = [issue('kling-v3', 'kling'), issue('vidu-q3', 'vidu')]
    await act(() =>
      client.invalidateQueries({ queryKey: MODEL_PRICING_ISSUES_QUERY_KEY })
    )
    expect(await screen.findByText('System Settings: 2')).toBeInTheDocument()

    // Every pricing save runs this invalidation.
    issues = []
    await act(() => invalidateModelPricing(client))
    await waitFor(() => expect(badgedEntries()).toHaveLength(0))
  })

  it('never asks for the count below the super administrator role', async () => {
    const { get } = await renderSidebar(
      '/dashboard/overview',
      ROLE.ADMIN,
      () => [issue('kling-v3', 'kling')]
    )

    expect(
      await screen.findByRole('list', { name: 'Badged entries' })
    ).toBeInTheDocument()
    expect(get).not.toHaveBeenCalledWith('/api/option/model_pricing/issues')
    expect(badgedEntries()).toHaveLength(0)
  })
})
