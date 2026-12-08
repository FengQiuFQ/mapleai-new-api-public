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
import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { ThemeSwitch } from '@/components/theme-switch'
import { ThemeProvider } from '@/context/theme-provider'

import { PageTitleProvider } from '../page-title'
import { SectionPageLayout } from '../section-page-layout'

function stubViewport(width: number) {
  vi.stubGlobal('innerWidth', width)
  vi.stubGlobal('matchMedia', (query: string) => ({
    matches: query === '(min-width: 1280px)' && width >= 1280,
    media: query,
    addEventListener: () => undefined,
    removeEventListener: () => undefined,
  }))
}

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  document.documentElement.classList.remove('light', 'dark')
})

/** A top bar slot next to the page, the way the console shell provides it. */
function Shell(props: { children: React.ReactNode }) {
  const [slot, setSlot] = useState<HTMLElement | null>(null)
  return (
    <>
      <header aria-label='Top bar' ref={setSlot} />
      <PageTitleProvider container={slot}>{props.children}</PageTitleProvider>
    </>
  )
}

function Page() {
  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>Keys</SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <button type='button'>Create key</button>
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <p>Rows</p>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}

describe('page title and actions', () => {
  it('on desktop the title and the actions sit in the top bar, once', async () => {
    stubViewport(1280)
    render(
      <Shell>
        <Page />
      </Shell>
    )

    const topBar = screen.getByRole('banner', { name: 'Top bar' })
    expect(
      await screen.findAllByRole('heading', { name: 'Keys' })
    ).toHaveLength(1)
    expect(topBar).toContainElement(
      screen.getByRole('heading', { name: 'Keys' })
    )
    expect(topBar).toContainElement(
      screen.getByRole('button', { name: 'Create key' })
    )
  })

  it.each([390, 768, 1024, 1279])(
    'at %ipx the actions stay in the page so they can wrap',
    async (width) => {
      stubViewport(width)
      render(
        <Shell>
          <Page />
        </Shell>
      )

      const topBar = screen.getByRole('banner', { name: 'Top bar' })
      expect(topBar).toContainElement(
        await screen.findByRole('heading', { name: 'Keys' })
      )
      expect(topBar).not.toContainElement(
        screen.getByRole('button', { name: 'Create key' })
      )
    }
  )

  it('outside the console shell the page shows its own title', () => {
    stubViewport(1280)
    render(<Page />)

    expect(screen.getByRole('heading', { name: 'Keys' })).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Create key' })
    ).toBeInTheDocument()
  })
})

describe('page toolbar', () => {
  it('puts the toolbar in its own strip above the scrolling content, not in the top bar', () => {
    stubViewport(1280)
    render(
      <Shell>
        <SectionPageLayout>
          <SectionPageLayout.Title>Dashboard</SectionPageLayout.Title>
          <SectionPageLayout.Toolbar>
            <button type='button'>Last 24 hours</button>
          </SectionPageLayout.Toolbar>
          <SectionPageLayout.Content>
            <p>Figures</p>
          </SectionPageLayout.Content>
        </SectionPageLayout>
      </Shell>
    )

    const topBar = screen.getByRole('banner', { name: 'Top bar' })
    const range = screen.getByRole('button', { name: 'Last 24 hours' })
    const strip = range.closest('[data-slot="page-toolbar"]')
    const figures = screen.getByText('Figures')

    expect(topBar).not.toContainElement(range)
    expect(strip).not.toBeNull()
    expect(strip).not.toContainElement(figures)
    expect(
      range.compareDocumentPosition(figures) & Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy()
  })

  it('leaves the strip out when the page has no toolbar', () => {
    stubViewport(1280)
    const { container } = render(
      <Shell>
        <Page />
      </Shell>
    )

    expect(container.querySelector('[data-slot="page-toolbar"]')).toBeNull()
  })
})

describe('theme switch', () => {
  it('one click turns the light theme dark and the next one turns it back', async () => {
    stubViewport(1280)
    vi.stubGlobal('localStorage', {
      getItem: () => 'light',
      setItem: () => undefined,
      removeItem: () => undefined,
    })
    const user = userEvent.setup()
    render(
      <ThemeProvider>
        <ThemeSwitch />
      </ThemeProvider>
    )
    const toggle = screen.getByRole('button', { name: 'Toggle theme' })

    await user.click(toggle)
    expect(document.documentElement).toHaveClass('dark')
    expect(screen.queryByRole('menu')).not.toBeInTheDocument()

    await user.click(toggle)
    expect(document.documentElement).toHaveClass('light')
  })
})
