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
import { fireEvent, render, screen } from '@testing-library/react'
import { expect, it, vi } from 'vitest'

import type { SubsiteFulfillment } from '../api'
import { SubsiteFulfillmentPanel } from '../application/fulfillment'

const ready: SubsiteFulfillment = {
  status: 'ready',
  domain: 's7.mapleai.dev',
  public_url: 'https://s7.mapleai.dev/',
  domain_status: 'active',
  groups_initialized: true,
  group_count: 2,
  email_status: 'sent',
  email_sent_at: '2026-12-10T08:00:00Z',
  ready_at: '2026-12-10T07:59:00Z',
  attempts: 1,
  last_error: '',
  updated_at: '2026-12-10T08:00:00Z',
}

it('keeps a verified website available when its opening email fails', () => {
  render(
    <SubsiteFulfillmentPanel
      fulfillment={{ ...ready, email_status: 'failed' }}
    />
  )
  expect(screen.getByRole('link', { name: 'Visit subsite' })).toHaveAttribute(
    'href',
    ready.public_url
  )
  expect(screen.getByText('Opening email failed')).toBeVisible()
  expect(
    screen.getByRole('button', { name: 'Copy subsite address' })
  ).toBeEnabled()
})

it.each([
  ['queued', 'Opening queued'],
  ['provisioning', 'Preparing your subsite'],
  ['failed', 'Subsite setup needs attention'],
  ['paused', 'Subsite setup paused'],
] as const)(
  'keeps the address unavailable while the server reports %s',
  (status, heading) => {
    render(<SubsiteFulfillmentPanel fulfillment={{ ...ready, status }} />)
    expect(screen.getByRole('heading', { name: heading })).toBeVisible()
    expect(screen.queryByRole('link', { name: 'Visit subsite' })).toBeNull()
    expect(
      screen.queryByRole('button', { name: 'Copy subsite address' })
    ).toBeNull()
  }
)

it.each([
  '',
  'http://s7.mapleai.dev/',
  'https://other.example/',
  'https://user:password@s7.mapleai.dev/',
  'https://s8.mapleai.dev/',
])(
  'does not publish an empty, unsafe or mismatched website address %s',
  (public_url) => {
    render(<SubsiteFulfillmentPanel fulfillment={{ ...ready, public_url }} />)
    expect(screen.queryByRole('link', { name: 'Visit subsite' })).toBeNull()
    expect(
      screen.getByRole('heading', { name: 'Preparing your subsite' })
    ).toBeVisible()
  }
)

it('offers setup guidance for an existing owner when opening details are not available', () => {
  const configureDomain = vi.fn()
  const configureGroups = vi.fn()
  render(
    <SubsiteFulfillmentPanel
      onConfigureDomain={configureDomain}
      onConfigureGroups={configureGroups}
    />
  )
  expect(
    screen.getByText(
      'Opening details are not available yet. Refresh to check again.'
    )
  ).toBeVisible()
  fireEvent.click(screen.getByRole('button', { name: 'Set up domain' }))
  fireEvent.click(screen.getByRole('button', { name: 'Set up groups' }))
  expect(configureDomain).toHaveBeenCalledOnce()
  expect(configureGroups).toHaveBeenCalledOnce()
  expect(screen.queryByRole('link', { name: 'Visit subsite' })).toBeNull()
})

it('shows a safe setup error and the next server-scheduled attempt', () => {
  render(
    <SubsiteFulfillmentPanel
      fulfillment={{
        ...ready,
        status: 'failed',
        public_url: '',
        last_error: 'Domain verification is pending',
        next_attempt_at: '2026-12-10T08:05:00Z',
      }}
    />
  )
  expect(screen.getByText('Domain verification is pending')).toBeVisible()
  expect(screen.getByText(/Next automatic attempt:/)).toBeVisible()
})
