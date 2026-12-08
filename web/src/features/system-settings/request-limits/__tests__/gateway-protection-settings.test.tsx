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
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance, type i18n } from 'i18next'
import { useState, type ReactNode } from 'react'
import { I18nextProvider } from 'react-i18next'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { SettingsPageProvider } from '../../components/settings-page-context'
import type { UpdateOptionRequest } from '../../types'
import { FirewallSection, type FirewallOptions } from '../firewall-section'
import {
  SecurityHeadersSection,
  type SecurityHeadersOptions,
} from '../security-headers-section'
import {
  UpstreamShieldSection,
  type UpstreamShieldOptions,
} from '../upstream-shield-section'

const firewallDefaults: FirewallOptions = {
  'maple_waf.enabled': true,
  'maple_waf.injection_mode': 'monitor',
  'maple_waf.ban_enabled': true,
  'maple_waf.ban_threshold': 10,
  'maple_waf.ban_window_seconds': 600,
  'maple_waf.ban_seconds': 1800,
  'maple_waf.ban_scope': 'non_relay',
  'maple_waf.ip_allowlist': [],
  'maple_waf.api_body_limit_mb': 32,
}

const headersDefaults: SecurityHeadersOptions = {
  'maple_headers.enabled': true,
  'maple_headers.csp_mode': 'report_only',
  'maple_headers.csp_extra_origins': [],
  'maple_headers.frame_options': 'SAMEORIGIN',
  'maple_headers.hsts_max_age': 0,
  'maple_headers.hsts_include_subdomains': false,
}

let testI18n: i18n

function Fixture(props: { children: ReactNode }) {
  const [container, setContainer] = useState<HTMLDivElement | null>(null)
  const [client] = useState(
    () => new QueryClient({ defaultOptions: { mutations: { retry: false } } })
  )

  return (
    <I18nextProvider i18n={testI18n}>
      <QueryClientProvider client={client}>
        <div ref={setContainer} />
        <SettingsPageProvider actionsContainer={container}>
          {props.children}
        </SettingsPageProvider>
      </QueryClientProvider>
    </I18nextProvider>
  )
}

function mockSavedOptions() {
  const saved: UpdateOptionRequest[] = []
  vi.spyOn(api, 'put').mockImplementation(async (_url, body) => {
    saved.push(body as UpdateOptionRequest)
    return { data: { success: true, message: '' } } as never
  })
  return saved
}

beforeEach(async () => {
  testI18n = createInstance()
  await testI18n.init({
    lng: 'en',
    fallbackLng: 'en',
    resources: { en: { translation: {} } },
    interpolation: { escapeValue: false },
  })
})

describe('Request Firewall settings', () => {
  it('saves only the changed options, with the allowlist as a JSON array string', async () => {
    const saved = mockSavedOptions()
    const user = userEvent.setup()
    render(
      <Fixture>
        <FirewallSection defaultValues={firewallDefaults} />
      </Fixture>
    )

    await user.type(
      screen.getByRole('textbox', { name: 'IP allowlist' }),
      '203.0.113.7\n2001:db8::/32'
    )
    const threshold = screen.getByRole('spinbutton', {
      name: 'Blocked requests before a ban',
    })
    await user.clear(threshold)
    await user.type(threshold, '25')
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))

    await waitFor(() => expect(saved).toHaveLength(2))
    expect(saved).toEqual([
      { key: 'maple_waf.ban_threshold', value: 25 },
      {
        key: 'maple_waf.ip_allowlist',
        value: '["203.0.113.7","2001:db8::/32"]',
      },
    ])
  })

  it('refuses to save an allowlist entry that is not an address', async () => {
    const saved = mockSavedOptions()
    const user = userEvent.setup()
    render(
      <Fixture>
        <FirewallSection defaultValues={firewallDefaults} />
      </Fixture>
    )

    await user.type(
      screen.getByRole('textbox', { name: 'IP allowlist' }),
      'office network'
    )
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))

    expect(
      await screen.findByText('Enter one IP address or CIDR range per line')
    ).toBeInTheDocument()
    expect(saved).toEqual([])
  })

  it('hides the ban tuning fields while bans are switched off', async () => {
    const user = userEvent.setup()
    render(
      <Fixture>
        <FirewallSection defaultValues={firewallDefaults} />
      </Fixture>
    )

    await user.click(
      screen.getByRole('switch', { name: 'Ban repeat offenders' })
    )

    expect(
      screen.queryByRole('spinbutton', {
        name: 'Blocked requests before a ban',
      })
    ).not.toBeInTheDocument()
    expect(
      screen.getByRole('spinbutton', {
        name: 'Console request body limit (MB)',
      })
    ).toBeInTheDocument()
  })
})

describe('Security Headers settings', () => {
  it('saves extra origins as a JSON array string together with the HSTS age', async () => {
    const saved = mockSavedOptions()
    const user = userEvent.setup()
    render(
      <Fixture>
        <SecurityHeadersSection defaultValues={headersDefaults} />
      </Fixture>
    )

    await user.type(
      screen.getByRole('textbox', { name: 'Additional allowed origins' }),
      'https://cdn.example.com'
    )
    const maxAge = screen.getByRole('spinbutton', {
      name: 'HSTS max age (seconds)',
    })
    await user.clear(maxAge)
    await user.type(maxAge, '31536000')
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))

    await waitFor(() => expect(saved).toHaveLength(2))
    expect(saved).toEqual([
      {
        key: 'maple_headers.csp_extra_origins',
        value: '["https://cdn.example.com"]',
      },
      { key: 'maple_headers.hsts_max_age', value: 31_536_000 },
    ])
  })

  it('refuses an origin that is not https or wss', async () => {
    const saved = mockSavedOptions()
    const user = userEvent.setup()
    render(
      <Fixture>
        <SecurityHeadersSection defaultValues={headersDefaults} />
      </Fixture>
    )

    await user.type(
      screen.getByRole('textbox', { name: 'Additional allowed origins' }),
      'http://cdn.example.com/app.js'
    )
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))

    expect(
      await screen.findByText(
        'Enter one https:// or wss:// origin per line, without a path'
      )
    ).toBeInTheDocument()
    expect(saved).toEqual([])
  })
})

describe('Upstream Shield settings', () => {
  const shieldDefaults: UpstreamShieldOptions = {
    'maple_shield.enabled': true,
    'maple_shield.success_body_mode': 'monitor',
    'maple_shield.extra_deny_terms': ['upstream.example'],
    'maple_shield.breaker_enabled': true,
    'maple_upstream.affinity_passthrough': true,
  }

  it('saves only the changed options, with the word list as a JSON array string', async () => {
    const saved = mockSavedOptions()
    const user = userEvent.setup()
    render(
      <Fixture>
        <UpstreamShieldSection defaultValues={shieldDefaults} />
      </Fixture>
    )

    await user.type(
      screen.getByRole('textbox', { name: 'Words that must never leave' }),
      '\nrelay.example'
    )
    await user.click(
      screen.getByRole('switch', { name: 'Pause failing channels' })
    )
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))

    await waitFor(() => expect(saved).toHaveLength(2))
    expect(saved).toEqual([
      {
        key: 'maple_shield.extra_deny_terms',
        value: '["upstream.example","relay.example"]',
      },
      { key: 'maple_shield.breaker_enabled', value: false },
    ])
  })

  it('shows the saved switches and an unknown mode as log only', () => {
    render(
      <Fixture>
        <UpstreamShieldSection
          defaultValues={{
            ...shieldDefaults,
            'maple_shield.enabled': false,
            'maple_shield.success_body_mode': 'surprise',
          }}
        />
      </Fixture>
    )

    expect(
      screen.getByRole('switch', { name: 'Hide upstream details' })
    ).not.toBeChecked()
    expect(
      screen.getByRole('switch', { name: 'Keep client session headers' })
    ).toBeChecked()
    expect(
      screen.getByRole('combobox', { name: 'Successful responses' })
    ).toHaveTextContent('Log only')
  })
})
