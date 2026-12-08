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
import { screen } from '@testing-library/react'
import { afterEach, beforeEach, expect, it } from 'vitest'

import { useSystemConfigStore } from '@/stores/system-config-store'

import { AuthLayout } from '../auth-layout'
import { renderAuthPage } from './fixtures'

const initialState = useSystemConfigStore.getState()

beforeEach(() => {
  useSystemConfigStore.getState().setConfig({
    systemName: 'Maple Test',
    logo: '/maple-test.svg',
  })
  useSystemConfigStore.getState().setLoading(false)
})

afterEach(() => {
  useSystemConfigStore.setState(initialState, true)
})

function follows(earlier: Element, later: Element) {
  return Boolean(
    earlier.compareDocumentPosition(later) & Node.DOCUMENT_POSITION_FOLLOWING
  )
}

it('shows the configured logo, site name and tagline as a link to the home page', async () => {
  renderAuthPage(
    <AuthLayout>
      <section>page card</section>
    </AuthLayout>
  )

  const siteName = await screen.findByRole('heading', {
    level: 1,
    name: 'Maple Test',
  })

  expect(screen.getByRole('img', { name: 'Logo' })).toHaveAttribute(
    'src',
    '/maple-test.svg'
  )
  expect(siteName.closest('a')).toHaveAttribute('href', '/')
  expect(
    screen.getByText('One key for every frontier model')
  ).toBeInTheDocument()
})

it('shows placeholders instead of a stale brand while the site config loads', async () => {
  useSystemConfigStore.getState().setLoading(true)

  renderAuthPage(
    <AuthLayout>
      <section>page card</section>
    </AuthLayout>
  )

  expect(await screen.findByText('page card')).toBeInTheDocument()
  expect(screen.queryByRole('heading', { level: 1 })).not.toBeInTheDocument()
  expect(screen.queryByRole('img', { name: 'Logo' })).not.toBeInTheDocument()
})

it('stacks brand, page card, switch line and legal footer in that order', async () => {
  renderAuthPage(
    <AuthLayout footer={<p>switch line</p>}>
      <section>page card</section>
    </AuthLayout>,
    { user_agreement_enabled: true }
  )

  const brand = await screen.findByRole('heading', { level: 1 })
  const card = screen.getByText('page card')
  const switchLine = screen.getByText('switch line')
  const legal = screen.getByRole('contentinfo')

  expect(follows(brand, card)).toBe(true)
  expect(follows(card, switchLine)).toBe(true)
  expect(follows(switchLine, legal)).toBe(true)
  expect(legal).toContainElement(
    screen.getByRole('link', { name: 'User Agreement' })
  )
})
