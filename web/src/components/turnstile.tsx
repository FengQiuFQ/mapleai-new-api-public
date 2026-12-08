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
import { useEffect, useRef } from 'react'

declare global {
  interface Window {
    turnstile?: {
      render: (
        element: HTMLElement,
        options: Record<string, unknown>
      ) => string | void
      remove?: (widgetId: string) => void
    }
  }
}

interface TurnstileProps {
  siteKey: string
  action: string
  onVerify: (token: string) => void
  onExpire?: () => void
  onError?: () => void
  appearance?: 'always' | 'interaction-only'
  onBeforeInteractive?: () => void
  className?: string
}

export function Turnstile({
  siteKey,
  action,
  onVerify,
  onExpire,
  onError,
  appearance,
  onBeforeInteractive,
  className,
}: TurnstileProps) {
  const ref = useRef<HTMLDivElement | null>(null)

  useEffect(() => {
    let active = true
    let widgetId: string | void
    let rendered = false
    const fail = () => {
      if (!active) return
      onExpire?.()
      onError?.()
    }
    const render = () => {
      if (!active || rendered || !ref.current || !window.turnstile) return
      rendered = true
      try {
        widgetId = window.turnstile.render(ref.current, {
          sitekey: siteKey,
          action,
          size: 'flexible',
          ...(appearance ? { appearance } : {}),
          ...(onBeforeInteractive
            ? {
                'before-interactive-callback': () => {
                  if (active) onBeforeInteractive()
                },
              }
            : {}),
          callback: (token: string) => {
            if (active) onVerify(token)
          },
          'error-callback': fail,
          'expired-callback': () => {
            if (active) onExpire?.()
          },
          'timeout-callback': () => {
            if (active) onExpire?.()
          },
        })
      } catch {
        fail()
      }
    }
    const scriptId = 'cf-turnstile'
    let script = document.querySelector<HTMLScriptElement>(`#${scriptId}`)
    const loaded = () => {
      if (window.turnstile) render()
      else fail()
    }
    if (window.turnstile) {
      render()
    } else {
      if (!script) {
        script = document.createElement('script')
        script.id = scriptId
        script.src =
          'https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit'
        script.async = true
        script.defer = true
        document.head.appendChild(script)
      }
      script.addEventListener('load', loaded)
      script.addEventListener('error', fail)
    }
    const timeout = window.setTimeout(() => {
      if (!rendered) fail()
    }, 15000)
    return () => {
      active = false
      window.clearTimeout(timeout)
      script?.removeEventListener('load', loaded)
      script?.removeEventListener('error', fail)
      if (widgetId) window.turnstile?.remove?.(widgetId)
    }
  }, [
    siteKey,
    action,
    onVerify,
    onExpire,
    onError,
    appearance,
    onBeforeInteractive,
  ])

  return <div ref={ref} className={className} />
}
