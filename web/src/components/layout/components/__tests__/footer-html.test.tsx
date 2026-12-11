import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { render, screen } from '@testing-library/react'
import { afterEach, expect, test } from 'vitest'

import { useSystemConfigStore } from '@/stores/system-config-store'

import { Footer } from '../footer'

afterEach(() => {
  useSystemConfigStore.setState(useSystemConfigStore.getInitialState(), true)
  window.localStorage.clear()
})

async function renderFooterWith(footerHtml: string) {
  useSystemConfigStore.getState().setConfig({ footerHtml })
  const router = createRouter({
    routeTree: createRootRoute({ component: () => <Footer /> }),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  await router.load()
  return render(
    <QueryClientProvider client={new QueryClient()}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
}

test('operator footer HTML keeps its formatting but loses active content', async () => {
  const view = await renderFooterWith(
    '<a href="https://example.com/terms">Terms</a>' +
      '<img src="x" onerror="window.__footerXss = 1" alt="badge">' +
      '<script>window.__footerXss = 2</script>' +
      '<a href="javascript:window.__footerXss = 3">bad link</a>'
  )

  const link = await screen.findByRole('link', { name: 'Terms' })
  expect(link.getAttribute('href')).toBe('https://example.com/terms')

  const footer = view.container.querySelector('footer')
  expect(footer?.querySelector('script')).toBeNull()
  expect(footer?.querySelector('[onerror]')).toBeNull()
  expect(screen.getByText('bad link').getAttribute('href')).toBeNull()
})

test('the default product brand is MapleAI', async () => {
  useSystemConfigStore.getState().setConfig({ systemName: '' })
  await renderFooterWith('')

  expect(await screen.findByRole('link', { name: /^MapleAI/ })).toBeVisible()
  expect(
    screen.queryByRole('link', {
      name: 'footer.columns.about.links.aboutProject',
    })
  ).not.toBeInTheDocument()
})

test.each(['', '<p>Own footer</p>'])(
  'production footer %s links to the local about page without an upstream product entry',
  async (footerHtml) => {
    useSystemConfigStore.getState().setConfig({ demoSiteEnabled: false })
    await renderFooterWith(footerHtml)

    expect(await screen.findByRole('link', { name: 'About' })).toHaveAttribute(
      'href',
      '/about'
    )
    expect(
      screen.queryByRole('link', { name: 'New API' })
    ).not.toBeInTheDocument()
  }
)

test.each(['', '<p>Own footer</p>'])(
  'demo footer %s retains the original project attribution',
  async (footerHtml) => {
    useSystemConfigStore.getState().setConfig({ demoSiteEnabled: true })
    await renderFooterWith(footerHtml)

    expect(
      await screen.findByRole('link', { name: 'New API' })
    ).toHaveAttribute('href', 'https://github.com/QuantumNous/new-api')
    expect(
      screen.queryByRole('link', { name: 'About' })
    ).not.toBeInTheDocument()
  }
)
