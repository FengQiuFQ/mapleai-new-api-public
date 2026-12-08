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
import { act, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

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

async function passTurnstile(turnstileToken: string) {
  act(() => turnstileRenders.at(-1)?.callback(turnstileToken))
  expect(connectedCapWidgets()).toHaveLength(0)
}

function submittedConfigs() {
  return vi.mocked(api.post).mock.calls.map(([, , config]) => config)
}

beforeEach(() => {
  turnstileRenders = installTurnstile()
  vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, message: '' },
  } as never)
})

afterEach(() => {
  vi.restoreAllMocks()
  delete window.turnstile
  localStorage.clear()
})

describe('human verification submission', () => {
  it('sends only the selected Turnstile token in a header', async () => {
    const user = userEvent.setup()
    renderVerifiedForm(bothEnabled)
    await passTurnstile('turnstile-1')

    await user.click(screen.getByRole('button', { name: 'Submit' }))

    await waitFor(() => expect(api.post).toHaveBeenCalledTimes(1))
    expect(submittedConfigs()[0]).toEqual({
      params: {},
      headers: { 'X-Turnstile-Token': 'turnstile-1' },
      disableDuplicate: true,
    })
  })

  it('mounts fresh widgets after a submission so no token is sent twice', async () => {
    const user = userEvent.setup()
    renderVerifiedForm(bothEnabled)
    await passTurnstile('turnstile-1')
    await user.click(screen.getByRole('button', { name: 'Submit' }))
    await waitFor(() => expect(api.post).toHaveBeenCalledTimes(1))

    expect(turnstileRenders).toHaveLength(2)
    expect(connectedCapWidgets()).toHaveLength(0)
    await user.click(screen.getByRole('button', { name: 'Submit' }))
    expect(api.post).toHaveBeenCalledTimes(1)

    await passTurnstile('turnstile-2')
    await user.click(screen.getByRole('button', { name: 'Submit' }))

    await waitFor(() => expect(api.post).toHaveBeenCalledTimes(2))
    expect(submittedConfigs()[1]).toMatchObject({
      params: {},
      headers: { 'X-Turnstile-Token': 'turnstile-2' },
    })
  })

  it('does not submit while the selected verifier is still solving', async () => {
    const user = userEvent.setup()
    renderVerifiedForm(bothEnabled)
    await user.click(screen.getByRole('button', { name: 'Submit' }))

    expect(api.post).not.toHaveBeenCalled()
  })

  it('drops Turnstile proofs on action changes and expiry and ignores retired widgets', async () => {
    const user = userEvent.setup()
    const view = renderVerifiedForm(bothEnabled, 'email')
    const old = turnstileRenders[0]
    act(() => old.callback('email-proof'))
    view.changeScope('register')
    expect(turnstileRenders.at(-1)?.action).toBe('register')
    act(() => old.callback('late-email-proof'))
    await user.click(screen.getByRole('button', { name: 'Submit' }))
    expect(api.post).not.toHaveBeenCalled()
    act(() => turnstileRenders.at(-1)?.callback('register-proof'))
    act(() => turnstileRenders.at(-1)?.['expired-callback']())
    await user.click(screen.getByRole('button', { name: 'Submit' }))
    expect(api.post).not.toHaveBeenCalled()
    act(() => turnstileRenders.at(-1)?.callback('fresh-proof'))
    await user.click(screen.getByRole('button', { name: 'Submit' }))
    await waitFor(() => expect(api.post).toHaveBeenCalledTimes(1))
    expect(submittedConfigs()[0]?.headers).toEqual({
      'X-Turnstile-Token': 'fresh-proof',
    })
  })

  it('drops a Cap token when the form switches to another scope', async () => {
    const user = userEvent.setup()
    const view = renderVerifiedForm({ cap_check: true }, 'email')
    await waitFor(() => expect(connectedCapWidgets()).toHaveLength(1))
    act(() => connectedCapWidgets()[0].pass('cap-email'))

    view.changeScope('register')
    await user.click(screen.getByRole('button', { name: 'Submit' }))
    expect(api.post).not.toHaveBeenCalled()

    await waitFor(() =>
      expect(connectedCapWidgets()[0]).toHaveAttribute(
        'data-cap-api-endpoint',
        '/api/cap/register/'
      )
    )
    act(() => connectedCapWidgets()[0].pass('cap-register'))
    await user.click(screen.getByRole('button', { name: 'Submit' }))

    await waitFor(() => expect(api.post).toHaveBeenCalledTimes(1))
    expect(submittedConfigs()[0]).toMatchObject({
      headers: { 'X-Cap-Token': 'cap-register' },
    })
  })

  it('sends no verification parts when neither verifier is enabled', async () => {
    const user = userEvent.setup()
    renderVerifiedForm({})

    await user.click(screen.getByRole('button', { name: 'Submit' }))

    await waitFor(() => expect(api.post).toHaveBeenCalledTimes(1))
    expect(submittedConfigs()[0]).toEqual({
      params: {},
      headers: {},
      disableDuplicate: true,
    })
  })

  it('reports the rejection code and refreshes the site status', async () => {
    vi.mocked(api.post).mockResolvedValue({
      data: {
        success: false,
        message: 'Human verification failed, please try again',
        code: 'HUMAN_CHECK_FAILED',
      },
    } as never)
    const get = vi.spyOn(api, 'get').mockResolvedValue({
      data: { success: true, data: { cap_check: false } },
    } as never)
    const user = userEvent.setup()
    renderVerifiedForm({ cap_check: true })
    await waitFor(() => expect(connectedCapWidgets()).toHaveLength(1))
    act(() => connectedCapWidgets()[0].pass('cap-1'))

    await user.click(screen.getByRole('button', { name: 'Submit' }))

    expect(
      await screen.findByText('HUMAN_CHECK_FAILED', { selector: 'output' })
    ).toBeInTheDocument()
    await waitFor(() => expect(get).toHaveBeenCalledWith('/api/status'))
    await waitFor(() =>
      expect(screen.queryByTestId('cap-widget-host')).not.toBeInTheDocument()
    )
  })
})
