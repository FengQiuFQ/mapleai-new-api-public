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
import { useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { cn } from '@/lib/utils'

import { loadCapWidget } from './cap-loader'

export interface CapWidgetProps {
  /** Widget API prefix for one scope, for example `/api/cap/login/`. */
  endpoint: string
  onVerify: (token: string) => void
  /** The token expired or the widget was reset. */
  onExpire?: () => void
  /** A widget error code, or `load_failed` when the widget cannot load. */
  onError?: (code: string) => void
  className?: string
}

type CapEventDetail = { token?: string; code?: string }

/**
 * The Cap proof-of-work widget, themed only through its CSS variables so it
 * follows the active palette. It starts solving as soon as it mounts, so the
 * visitor normally never has to click it.
 *
 * The custom element is created imperatively: it writes its own light DOM
 * (a hidden input), which React must not reconcile.
 */
export function CapWidget(props: CapWidgetProps) {
  const { t } = useTranslation()
  const hostRef = useRef<HTMLDivElement>(null)
  const callbacks = useRef(props)
  const [loadState, setLoadState] = useState<'loading' | 'ready' | 'failed'>(
    'loading'
  )

  useEffect(() => {
    callbacks.current = props
  })

  useEffect(() => {
    let active = true
    loadCapWidget()
      .then(() => {
        if (active) setLoadState('ready')
      })
      .catch(() => {
        if (!active) return
        setLoadState('failed')
        callbacks.current.onError?.('load_failed')
      })
    return () => {
      active = false
    }
  }, [])

  // The widget reads its labels once, when it connects. Its built-in
  // translations miss several interface languages, so every label is passed.
  const labels = useMemo(
    () => ({
      'initial-state': t("Verify you're human"),
      'verifying-label': t('Verifying...'),
      'solved-label': t("You're a human"),
      'error-label': t('Verification failed. Click to retry.'),
      'wasm-disabled': t('Enable WebAssembly for faster verification'),
      'group-aria-label': t('Human verification'),
      'verify-aria-label': t("Click to verify you're a human"),
      'verifying-aria-label': t("Verifying you're a human, please wait"),
      'verified-aria-label': t(
        "We have verified you're a human, you may now continue"
      ),
      'error-aria-label': t('An error occurred, please try again'),
    }),
    [t]
  )

  useEffect(() => {
    const host = hostRef.current
    if (loadState !== 'ready' || !host) return
    const widget = document.createElement('cap-widget')
    widget.setAttribute('data-cap-api-endpoint', props.endpoint)
    widget.setAttribute('data-cap-disable-haptics', '')
    for (const [name, value] of Object.entries(labels)) {
      widget.setAttribute(`data-cap-i18n-${name}`, value)
    }
    const handleSolve = (event: Event) => {
      const token = (event as CustomEvent<CapEventDetail>).detail?.token
      if (token) callbacks.current.onVerify(token)
    }
    const handleReset = () => callbacks.current.onExpire?.()
    const handleError = (event: Event) => {
      const code = (event as CustomEvent<CapEventDetail>).detail?.code
      callbacks.current.onError?.(code || 'unknown')
    }
    widget.addEventListener('solve', handleSolve)
    widget.addEventListener('reset', handleReset)
    widget.addEventListener('error', handleError)
    host.appendChild(widget)
    // Failures also arrive as an "error" event, which handleError reports.
    widget.solve().catch(() => undefined)
    return () => {
      // Listeners go first: removing the element resets it, and that reset
      // must not clear a token the next widget generation already holds.
      widget.removeEventListener('solve', handleSolve)
      widget.removeEventListener('reset', handleReset)
      widget.removeEventListener('error', handleError)
      widget.remove()
    }
  }, [loadState, props.endpoint, labels])

  return (
    <div className={cn('min-h-[58px]', props.className)}>
      <div
        ref={hostRef}
        data-testid='cap-widget-host'
        className={cn(
          '[&>cap-widget]:block',
          '[--cap-widget-width:min(100%,300px)]',
          '[--cap-background:var(--card)]',
          '[--cap-border-color:var(--border)]',
          '[--cap-border-radius:var(--radius-md)]',
          '[--cap-color:var(--foreground)]',
          '[--cap-checkbox-border:1px_solid_var(--border)]',
          '[--cap-checkbox-border-radius:var(--radius-sm)]',
          '[--cap-checkbox-background:var(--background)]',
          '[--cap-spinner-color:var(--primary)]',
          '[--cap-spinner-background-color:var(--border)]',
          '[--cap-focus-ring:var(--ring)]',
          '[--cap-invalid-border-color:var(--destructive)]',
          '[--cap-troubleshoot-color:var(--primary)]'
        )}
      />
      {loadState === 'failed' && (
        <p role='alert' className='text-destructive text-sm'>
          {t(
            'Human verification could not be loaded. Refresh the page and try again.'
          )}
        </p>
      )}
    </div>
  )
}
