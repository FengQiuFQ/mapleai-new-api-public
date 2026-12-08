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
  Outlet,
  RouterProvider,
} from '@tanstack/react-router'
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { SectionPageLayout } from '../section-page-layout'

const scrollToDescriptor = Object.getOwnPropertyDescriptor(
  HTMLElement.prototype,
  'scrollTo'
)

afterEach(() => {
  vi.restoreAllMocks()
  if (scrollToDescriptor) {
    Object.defineProperty(HTMLElement.prototype, 'scrollTo', scrollToDescriptor)
  } else {
    Reflect.deleteProperty(HTMLElement.prototype, 'scrollTo')
  }
})

function Page({ title }: { title: string }) {
  return (
    <SectionPageLayout>
      <SectionPageLayout.Content>
        <p>{title}</p>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}

describe('console content scroll restoration', () => {
  it('resets new pages and restores each history entry inside the real scrolling region', async () => {
    // jsdom stores scrollTop but does not implement scrollTo.
    vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined)
    Object.defineProperty(HTMLElement.prototype, 'scrollTo', {
      configurable: true,
      value(this: HTMLElement, options: ScrollToOptions) {
        this.scrollTop = options.top ?? 0
        this.scrollLeft = options.left ?? 0
      },
    })
    const root = createRootRoute({ component: Outlet })
    const first = createRoute({
      getParentRoute: () => root,
      path: '/first',
      component: () => <Page title='First page' />,
    })
    const second = createRoute({
      getParentRoute: () => root,
      path: '/second',
      component: () => <Page title='Second page' />,
    })
    const router = createRouter({
      routeTree: root.addChildren([first, second]),
      history: createMemoryHistory({ initialEntries: ['/first'] }),
      scrollRestoration: true,
      scrollToTopSelectors: ['[data-slot="page-content"]'],
    })
    await router.load()
    render(<RouterProvider router={router} />)

    const scrollRegion = async (title: string) => {
      const text = await screen.findByText(title)
      const region = text.closest<HTMLElement>('[data-slot="page-content"]')
      if (!region) throw new Error('Missing console scroll region')
      return region
    }
    const firstRegion = await scrollRegion('First page')
    firstRegion.scrollTop = 240
    fireEvent.scroll(firstRegion)
    await act(() => router.navigate({ to: '/second' as never }))
    const secondRegion = await scrollRegion('Second page')
    await waitFor(() => expect(secondRegion.scrollTop).toBe(0))
    secondRegion.scrollTop = 90
    fireEvent.scroll(secondRegion)

    await act(() => router.history.back())
    const restoredFirst = await scrollRegion('First page')
    await waitFor(() => expect(restoredFirst.scrollTop).toBe(240))

    await act(() => router.history.forward())
    const restoredSecond = await scrollRegion('Second page')
    await waitFor(() => expect(restoredSecond.scrollTop).toBe(90))
  })
})
