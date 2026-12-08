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
import { act, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { Turnstile } from '@/components/turnstile'

import {
  connectedCapWidgets,
  installTurnstile,
  renderVerifiedForm,
  type TurnstileOptions,
} from './fixtures'

vi.mock('@cap.js/widget', () => import('./fixtures'))

const bothEnabled = {
  turnstile_check: true,
  turnstile_site_key: 'site-key',
  cap_check: true,
  cap_api_endpoint: '/api/cap/',
}

let turnstileRenders: TurnstileOptions[]

beforeEach(() => {
  turnstileRenders = installTurnstile()
})

afterEach(() => {
  delete window.turnstile
  localStorage.clear()
})

describe('human verification order', () => {
  it('forwards interaction-only presentation and the official callback only while mounted', () => {
    const interact = vi.fn()
    const view = render(
      <Turnstile
        siteKey='site-key'
        action='login'
        appearance='interaction-only'
        onBeforeInteractive={interact}
        onVerify={vi.fn()}
      />
    )
    const options = turnstileRenders[0]
    expect(options.appearance).toBe('interaction-only')
    expect(interact).not.toHaveBeenCalled()
    act(() => options['before-interactive-callback']?.())
    expect(interact).toHaveBeenCalledOnce()
    view.unmount()
    act(() => options['before-interactive-callback']?.())
    expect(interact).toHaveBeenCalledOnce()
  })

  it('uses only Turnstile when both stored options are enabled', () => {
    renderVerifiedForm(bothEnabled)

    expect(turnstileRenders).toHaveLength(1)
    expect(turnstileRenders[0].sitekey).toBe('site-key')
    expect(turnstileRenders[0].action).toBe('login')
    expect(screen.queryByTestId('cap-widget-loading')).not.toBeInTheDocument()
    expect(screen.queryByTestId('cap-widget-host')).not.toBeInTheDocument()

    act(() => turnstileRenders[0].callback('turnstile-1'))

    expect(connectedCapWidgets()).toHaveLength(0)
  })

  it('starts Cap right away for the form scope when Turnstile is off', async () => {
    renderVerifiedForm(
      { cap_check: true, cap_api_endpoint: '/api/cap/' },
      'reset'
    )

    await waitFor(() => expect(connectedCapWidgets()).toHaveLength(1))
    expect(turnstileRenders).toHaveLength(0)
    expect(connectedCapWidgets()[0]).toHaveAttribute(
      'data-cap-api-endpoint',
      '/api/cap/reset/'
    )
  })

  it('uses the default Cap endpoint when the cached status predates it', async () => {
    renderVerifiedForm({ cap_check: true }, 'checkin')

    await waitFor(() => expect(connectedCapWidgets()).toHaveLength(1))
    expect(connectedCapWidgets()[0]).toHaveAttribute(
      'data-cap-api-endpoint',
      '/api/cap/checkin/'
    )
  })

  it('renders no widget when neither verifier is enabled', () => {
    renderVerifiedForm({ turnstile_check: false, cap_check: false })

    expect(turnstileRenders).toHaveLength(0)
    expect(screen.queryByTestId('cap-widget-loading')).not.toBeInTheDocument()
    expect(screen.queryByTestId('cap-widget-host')).not.toBeInTheDocument()
  })
})
