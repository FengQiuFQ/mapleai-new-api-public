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
import { render } from '@testing-library/react'

import { STATUS_QUERY_KEY } from '@/lib/status-query'

import type { HumanVerificationScope } from '..'
import { VerifiedForm } from './verified-form'

/**
 * Stand-in for the `<cap-widget>` element. `vi.mock('@cap.js/widget')` loads
 * this module, which defines it; tests pass it with `pass()`.
 */
class FakeCapWidget extends HTMLElement {
  solve() {
    return Promise.resolve()
  }

  pass(token: string) {
    this.dispatchEvent(new CustomEvent('solve', { detail: { token } }))
  }
}

if (!customElements.get('cap-widget')) {
  customElements.define('cap-widget', FakeCapWidget)
}

/** The Cap widgets currently in the document, oldest first. */
export function connectedCapWidgets() {
  return [...document.querySelectorAll<FakeCapWidget>('cap-widget')]
}

export type TurnstileOptions = {
  sitekey: string
  action: string
  appearance?: 'always' | 'interaction-only'
  'before-interactive-callback'?: () => void
  callback: (token: string) => void
  'expired-callback': () => void
  'error-callback': () => void
}

/** Every Turnstile widget rendered from now on, oldest first. */
export function installTurnstile(): TurnstileOptions[] {
  const renders: TurnstileOptions[] = []
  window.turnstile = {
    render: (_element, options) => {
      renders.push(options as TurnstileOptions)
    },
  }
  return renders
}

/** Render `VerifiedForm` against a cached `/api/status` payload. */
export function renderVerifiedForm(
  status: Record<string, unknown>,
  scope: HumanVerificationScope = 'login'
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  client.setQueryData(STATUS_QUERY_KEY, status)
  const view = render(
    <QueryClientProvider client={client}>
      <VerifiedForm scope={scope} />
    </QueryClientProvider>
  )
  return {
    ...view,
    changeScope: (next: HumanVerificationScope) =>
      view.rerender(
        <QueryClientProvider client={client}>
          <VerifiedForm scope={next} />
        </QueryClientProvider>
      ),
  }
}
