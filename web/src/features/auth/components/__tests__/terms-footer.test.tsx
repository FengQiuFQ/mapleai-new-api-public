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
import { render, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { LEGAL_DOCUMENTS } from '@/features/legal/catalog'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { TermsFooter } from '../terms-footer'

const initialState = useSystemConfigStore.getState()

it('shows all published policies in a wrapping footer without dropping the copyright', () => {
  render(
    <TermsFooter
      status={{
        legal_documents: LEGAL_DOCUMENTS.map((document) => document.id),
      }}
    />
  )
  const navigation = screen.getByRole('navigation', { name: 'Legal' })
  expect(within(navigation).getAllByRole('link')).toHaveLength(8)
  expect(navigation).toHaveClass('flex-wrap')
  expect(screen.getByRole('contentinfo')).toHaveTextContent('Maple Test')
})

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(new Date('2031-06-01T00:00:00Z'))
  useSystemConfigStore.getState().setConfig({ systemName: 'Maple Test' })
})

afterEach(() => {
  vi.useRealTimers()
  useSystemConfigStore.setState(initialState, true)
})

it('links only the legal documents the site has enabled', () => {
  render(<TermsFooter status={{ privacy_policy_enabled: true }} />)

  const links = within(
    screen.getByRole('navigation', { name: 'Legal' })
  ).getAllByRole('link')

  expect(links).toHaveLength(1)
  expect(links[0]).toHaveTextContent('Privacy Policy')
  expect(links[0]).toHaveAttribute('href', '/privacy-policy')
})

it('links the user agreement before the privacy policy when both are enabled', () => {
  render(
    <TermsFooter
      status={{ user_agreement_enabled: true, privacy_policy_enabled: true }}
    />
  )

  const links = within(
    screen.getByRole('navigation', { name: 'Legal' })
  ).getAllByRole('link')

  expect(links.map((link) => link.getAttribute('href'))).toEqual([
    '/user-agreement',
    '/privacy-policy',
  ])
})

it('shows the copyright with the site name and current year', () => {
  render(<TermsFooter status={{ user_agreement_enabled: true }} />)

  expect(screen.getByRole('contentinfo')).toHaveTextContent(
    '© 2031 Maple Test.'
  )
})

it('keeps the copyright and drops the links row when no document is enabled', () => {
  render(<TermsFooter status={{}} />)

  expect(screen.queryByRole('navigation')).not.toBeInTheDocument()
  expect(screen.queryByRole('link')).not.toBeInTheDocument()
  expect(screen.getByRole('contentinfo')).toHaveTextContent(
    '© 2031 Maple Test.'
  )
})
