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
import i18n from 'i18next'
import { StrictMode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { AppHumanCheckPage } from '../page'

const provider = vi.hoisted(() => ({
  turnstile: null as null | {
    action: string
    appearance?: 'always' | 'interaction-only'
    onBeforeInteractive?: () => void
    onVerify: (token: string) => void
    onExpire: () => void
    onError: () => void
  },
  cap: null as null | {
    endpoint: string
    onVerify: (token: string) => void
    onExpire: () => void
    onError: (code: string) => void
  },
}))

// The external challenge is the only mocked UI boundary; HumanVerification is real.
vi.mock('@/components/turnstile', () => ({
  Turnstile: (props: NonNullable<typeof provider.turnstile>) => {
    provider.turnstile = props
    return <div aria-label='Turnstile challenge'>{props.action}</div>
  },
}))
vi.mock('@/components/human-verification/cap-widget', () => ({
  CapWidget: (props: NonNullable<typeof provider.cap>) => {
    provider.cap = props
    return <div aria-label='Cap challenge'>{props.endpoint}</div>
  },
}))

const nonce = 'A'.repeat(43)
const query = `?scope=login&nonce=${nonce}`
const postMessage = vi.fn()
const fetchStatus = vi.fn()

beforeEach(() => {
  vi.stubGlobal('location', new URL('https://mapleai.dev/app/human-check'))
  vi.stubGlobal('fetch', fetchStatus)
  window.MapleHumanVerification = { postMessage }
  provider.turnstile = null
  provider.cap = null
  fetchStatus.mockImplementation(() =>
    Promise.resolve(
      new Response(
        JSON.stringify({
          success: true,
          data: {
            turnstile_check: true,
            turnstile_site_key: 'site-key',
            cap_check: true,
          },
        })
      )
    )
  )
})
afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
  delete window.MapleHumanVerification
  vi.clearAllMocks()
})

describe('embedded app human verification', () => {
  it('updates the browser title and heading together when the language changes', async () => {
    i18n.addResourceBundle('zh', 'translation', {
      'Human verification': '人机验证',
    })
    const originalTitle = document.title
    const view = render(<AppHumanCheckPage search={query} />)
    try {
      expect(screen.getByRole('heading')).toHaveTextContent(
        'Human verification'
      )
      expect(document.title).toBe('MapleAI · Human verification')

      await act(async () => {
        await i18n.changeLanguage('zh')
      })
      expect(screen.getByRole('heading')).toHaveTextContent('人机验证')
      expect(document.title).toBe('MapleAI · 人机验证')
    } finally {
      view.unmount()
      await i18n.changeLanguage('en')
      i18n.removeResourceBundle('zh', 'translation')
      document.title = originalTitle
    }
  })

  it.each(['login', 'checkin'])(
    'runs background Turnstile for %s and reports only a real interaction request once',
    async (scope) => {
      render(
        <AppHumanCheckPage
          search={`?scope=${scope}&nonce=${nonce}&presentation=background`}
        />
      )
      await screen.findByLabelText('Turnstile challenge')
      expect(provider.turnstile?.action).toBe(scope)
      expect(provider.turnstile?.appearance).toBe('interaction-only')
      expect(screen.queryByRole('img')).not.toBeInTheDocument()
      expect(screen.queryByRole('heading')).not.toBeInTheDocument()
      expect(screen.queryByRole('status')).not.toBeInTheDocument()
      expect(postMessage).not.toHaveBeenCalled()

      act(() => provider.turnstile?.onBeforeInteractive?.())
      act(() => provider.turnstile?.onBeforeInteractive?.())
      expect(postMessage).toHaveBeenCalledExactlyOnceWith(
        JSON.stringify({
          type: 'maple.human.interaction',
          version: 1,
          nonce,
          scope,
        })
      )
      act(() => provider.turnstile?.onVerify('background-token'))
      expect(JSON.parse(postMessage.mock.calls[1][0])).toEqual({
        type: 'maple.human.verified',
        version: 1,
        nonce,
        scope,
        turnstile_token: 'background-token',
        cap_token: '',
      })
      act(() => provider.turnstile?.onBeforeInteractive?.())
      expect(postMessage).toHaveBeenCalledTimes(2)
    }
  )

  it('keeps the default presentation unchanged and does not request a native container', async () => {
    render(<AppHumanCheckPage search={query} />)
    await screen.findByLabelText('Turnstile challenge')
    expect(provider.turnstile?.appearance).toBeUndefined()
    expect(screen.getByRole('heading')).toHaveTextContent('Human verification')
    expect(screen.getByRole('img')).toHaveAttribute('src', '/maple-logo.svg')
    act(() => provider.turnstile?.onBeforeInteractive?.())
    expect(postMessage).not.toHaveBeenCalled()
  })

  it('starts a fresh round on presentation changes and ignores stale interaction callbacks', async () => {
    const view = render(
      <AppHumanCheckPage search={`${query}&presentation=background`} />
    )
    await screen.findByLabelText('Turnstile challenge')
    const previous = provider.turnstile
    view.rerender(<AppHumanCheckPage search={query} />)
    await waitFor(() => expect(provider.turnstile?.appearance).toBeUndefined())
    act(() => previous?.onBeforeInteractive?.())
    act(() => previous?.onVerify('stale-token'))
    expect(postMessage).not.toHaveBeenCalled()
  })

  it.each(['error', 'expire'] as const)(
    'reports background %s without a success or later interaction',
    async (failure) => {
      render(<AppHumanCheckPage search={`${query}&presentation=background`} />)
      await screen.findByLabelText('Turnstile challenge')
      const current = provider.turnstile
      await act(async () => {
        if (failure === 'error') current?.onError()
        else current?.onExpire()
      })
      expect(JSON.parse(postMessage.mock.calls[0][0]).type).toBe(
        failure === 'error' ? 'maple.human.error' : 'maple.human.expired'
      )
      act(() => current?.onBeforeInteractive?.())
      act(() => current?.onVerify('late-token'))
      expect(postMessage).toHaveBeenCalledTimes(1)
    }
  )

  it('expires a late background interaction even when the timer has not run', async () => {
    render(<AppHumanCheckPage search={`${query}&presentation=background`} />)
    await screen.findByLabelText('Turnstile challenge')
    vi.spyOn(Date, 'now').mockReturnValue(Date.now() + 120001)
    act(() => provider.turnstile?.onBeforeInteractive?.())
    expect(JSON.parse(postMessage.mock.calls[0][0]).type).toBe(
      'maple.human.expired'
    )
  })

  it('sends one empty receipt only after a real public response confirms verification is disabled, including StrictMode replay', async () => {
    fetchStatus.mockImplementation(() =>
      Promise.resolve(new Response(JSON.stringify({ success: true, data: {} })))
    )
    render(
      <StrictMode>
        <AppHumanCheckPage search={query} />
      </StrictMode>
    )
    await waitFor(() => expect(postMessage).toHaveBeenCalledOnce())
    expect(JSON.parse(postMessage.mock.calls[0][0])).toEqual({
      type: 'maple.human.verified',
      version: 1,
      nonce,
      scope: 'login',
      turnstile_token: '',
      cap_token: '',
    })
  })

  it('does not expose challenges or a native receipt from a subframe', () => {
    const frame = new Proxy(window, {
      get: (target, property) =>
        property === 'top' ? {} : Reflect.get(target, property),
    })
    vi.stubGlobal('window', frame)
    render(<AppHumanCheckPage search={query} />)
    expect(fetchStatus).not.toHaveBeenCalled()
    expect(postMessage).not.toHaveBeenCalled()
  })

  it('uses only anonymous public configuration, sends the frozen login receipt once and keeps tokens out of storage', async () => {
    const storage = vi.spyOn(Storage.prototype, 'setItem')
    render(<AppHumanCheckPage search={query} />)
    await screen.findByLabelText('Turnstile challenge')
    expect(fetchStatus).toHaveBeenCalledWith(
      '/api/status',
      expect.objectContaining({
        credentials: 'omit',
        cache: 'no-store',
        referrerPolicy: 'no-referrer',
      })
    )
    expect(screen.queryByLabelText('Cap challenge')).not.toBeInTheDocument()
    expect(postMessage).not.toHaveBeenCalled()
    act(() => provider.turnstile?.onVerify('single-use-token'))
    expect(postMessage).toHaveBeenCalledExactlyOnceWith(
      JSON.stringify({
        type: 'maple.human.verified',
        version: 1,
        nonce,
        scope: 'login',
        turnstile_token: 'single-use-token',
        cap_token: '',
      })
    )
    act(() => provider.turnstile?.onVerify('another-token'))
    expect(postMessage).toHaveBeenCalledTimes(1)
    expect(storage).not.toHaveBeenCalled()
    expect(location.href).not.toContain('single-use-token')
    expect(screen.queryByRole('textbox')).not.toBeInTheDocument()
  })

  it.each(['email', 'register', 'checkin'])(
    'solves a fresh Cap challenge only for %s',
    async (scope) => {
      fetchStatus.mockResolvedValue(
        new Response(
          JSON.stringify({ success: true, data: { cap_check: true } })
        )
      )
      render(<AppHumanCheckPage search={`?scope=${scope}&nonce=${nonce}`} />)
      await screen.findByLabelText('Cap challenge')
      expect(provider.cap?.endpoint).toBe(`/api/cap/${scope}/`)
      act(() => provider.cap?.onVerify('cap-proof'))
      expect(JSON.parse(postMessage.mock.calls[0][0])).toEqual({
        type: 'maple.human.verified',
        version: 1,
        nonce,
        scope,
        turnstile_token: '',
        cap_token: 'cap-proof',
      })
    }
  )

  it.each([
    `?scope=reset&nonce=${nonce}`,
    `?scope=login&nonce=${'A'.repeat(42)}`,
    `?scope=login&nonce=${'A'.repeat(42)}B`,
    `?scope=login&scope=register&nonce=${nonce}`,
    `?scope=login&nonce=${nonce}&nonce=${nonce}`,
    `${query}&presentation=unknown`,
    `${query}&presentation=background&presentation=background`,
  ])(
    'does not start a challenge for invalid scope or nonce: %s',
    async (search) => {
      render(<AppHumanCheckPage search={search} />)
      expect(screen.getByRole('alert')).toHaveTextContent('Invalid parameters')
      expect(fetchStatus).not.toHaveBeenCalled()
      expect(postMessage).not.toHaveBeenCalled()
    }
  )

  it('requires the fixed HTTPS origin and app bridge before loading a challenge', () => {
    vi.stubGlobal('location', new URL('http://mapleai.dev/app/human-check'))
    const view = render(<AppHumanCheckPage search={query} />)
    expect(fetchStatus).not.toHaveBeenCalled()
    vi.stubGlobal('location', new URL('https://mapleai.dev/app/human-check'))
    delete window.MapleHumanVerification
    view.rerender(<AppHumanCheckPage search={query} />)
    expect(fetchStatus).not.toHaveBeenCalled()
    expect(postMessage).not.toHaveBeenCalled()
  })

  it('sends expiration without re-emitting the previous token and ignores late solver callbacks', async () => {
    render(<AppHumanCheckPage search={query} />)
    await screen.findByLabelText('Turnstile challenge')
    act(() => provider.turnstile?.onVerify('old-token'))
    await act(async () => provider.turnstile?.onExpire())
    expect(JSON.parse(postMessage.mock.calls[1][0])).toEqual({
      type: 'maple.human.expired',
      version: 1,
      nonce,
      scope: 'login',
      turnstile_token: '',
      cap_token: '',
    })
    act(() => provider.turnstile?.onVerify('late-token'))
    expect(postMessage).toHaveBeenCalledTimes(2)
  })

  it('rejects oversized tokens with a fixed error code, never returning the input', async () => {
    render(<AppHumanCheckPage search={query} />)
    await screen.findByLabelText('Turnstile challenge')
    act(() => provider.turnstile?.onVerify('x'.repeat(8193)))
    expect(JSON.parse(postMessage.mock.calls[0][0])).toEqual({
      type: 'maple.human.error',
      version: 1,
      nonce,
      scope: 'login',
      turnstile_token: '',
      cap_token: '',
      code: 'invalid_token',
    })
  })

  it('expires the page at 120 seconds and ignores a late solve', async () => {
    render(<AppHumanCheckPage search={query} />)
    await screen.findByLabelText('Turnstile challenge')
    vi.useFakeTimers()
    // Start a fresh round under the controlled timer.
    render(<AppHumanCheckPage search={`?scope=register&nonce=${nonce}`} />)
    await act(async () => {
      await Promise.resolve()
    })
    act(() => vi.advanceTimersByTime(120000))
    expect(
      postMessage.mock.calls.some(
        ([raw]) => JSON.parse(raw).type === 'maple.human.expired'
      )
    ).toBe(true)
    const count = postMessage.mock.calls.length
    act(() => provider.turnstile?.onVerify('late'))
    expect(postMessage).toHaveBeenCalledTimes(count)
  })

  it('rejects a solve past the deadline even if the background timer did not run', async () => {
    render(<AppHumanCheckPage search={query} />)
    await screen.findByLabelText('Turnstile challenge')
    const late = Date.now() + 120001
    vi.spyOn(Date, 'now').mockReturnValue(late)
    act(() => provider.turnstile?.onVerify('late'))
    expect(JSON.parse(postMessage.mock.calls[0][0]).type).toBe(
      'maple.human.expired'
    )
  })

  it('does not send a stale receipt after unmount and refreshes verification on nonce changes', async () => {
    const view = render(<AppHumanCheckPage search={query} />)
    await screen.findByLabelText('Turnstile challenge')
    const old = provider.turnstile
    const freshNonce = `E${'A'.repeat(42)}`
    view.rerender(
      <AppHumanCheckPage search={`?scope=email&nonce=${freshNonce}`} />
    )
    await waitFor(() => expect(provider.turnstile?.action).toBe('email'))
    act(() => old?.onVerify('stale'))
    expect(postMessage).not.toHaveBeenCalled()
    const current = provider.turnstile
    view.unmount()
    act(() => current?.onVerify('after-unmount'))
    expect(postMessage).not.toHaveBeenCalled()
  })

  it('reports a fixed configuration error without echoing server text', async () => {
    fetchStatus.mockResolvedValue(
      new Response(
        JSON.stringify({ success: false, message: 'internal-secret' })
      )
    )
    render(<AppHumanCheckPage search={query} />)
    await waitFor(() => expect(postMessage).toHaveBeenCalledOnce())
    expect(JSON.parse(postMessage.mock.calls[0][0]).code).toBe(
      'configuration_unavailable'
    )
    expect(postMessage.mock.calls[0][0]).not.toContain('internal-secret')
  })
})
