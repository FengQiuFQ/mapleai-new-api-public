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
import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { HumanVerification } from '@/components/human-verification/human-verification'
import type { HumanVerificationWidgetState } from '@/components/human-verification/use-human-verification'

declare global {
  interface Window {
    MapleHumanVerification?: { postMessage: (message: string) => void }
  }
}

type Scope = 'login' | 'register' | 'email' | 'checkin'
type MessageType = 'verified' | 'expired' | 'error'
interface RequestContext {
  scope: Scope
  nonce: string
  background: boolean
}
interface Configuration {
  turnstile: boolean
  cap: boolean
  siteKey: string
}

function requestContext(search: string): RequestContext | null {
  const params = new URLSearchParams(search)
  const scope = params.get('scope')
  const nonce = params.get('nonce') || ''
  const presentation = params.get('presentation')
  if (
    params.getAll('scope').length !== 1 ||
    params.getAll('nonce').length !== 1 ||
    params.getAll('presentation').length > 1 ||
    (presentation !== null && presentation !== 'background') ||
    !['login', 'register', 'email', 'checkin'].includes(scope || '') ||
    !/^[A-Za-z0-9_-]{42}[AEIMQUYcgkosw048]$/.test(nonce)
  ) {
    return null
  }
  return {
    scope: scope as Scope,
    nonce,
    background: presentation === 'background',
  }
}

function bridgeAvailable(): boolean {
  return (
    location.origin === 'https://mapleai.dev' &&
    window.top === window &&
    typeof window.MapleHumanVerification?.postMessage === 'function'
  )
}

function HumanCheckRound(props: { request: RequestContext; heading: string }) {
  const { t } = useTranslation()
  const scope = props.request.scope
  const nonce = props.request.nonce
  const background = props.request.background
  const [configuration, setConfiguration] = useState<Configuration | null>(null)
  const [phase, setPhase] = useState<'waiting' | MessageType>('waiting')
  const active = useRef(false)
  const terminal = useRef(false)
  const verified = useRef(false)
  const interactionPublished = useRef(false)
  const deadline = useRef(0)

  const publish = useCallback(
    (
      type: MessageType | 'interaction',
      token = '',
      kind = '',
      code?: string
    ) => {
      if (!active.current || !bridgeAvailable()) return
      const message = JSON.stringify({
        type: `maple.human.${type}`,
        version: 1,
        nonce,
        scope,
        ...(type === 'interaction'
          ? {}
          : {
              turnstile_token: kind === 'turnstile' ? token : '',
              cap_token: kind === 'cap' ? token : '',
            }),
        ...(code ? { code } : {}),
      })
      if (new TextEncoder().encode(message).byteLength > 32768) return
      try {
        window.MapleHumanVerification?.postMessage(message)
      } catch {
        setPhase('error')
      }
    },
    [nonce, scope]
  )

  const finish = useCallback(
    (type: 'error' | 'expired', code?: string) => {
      if (!active.current || terminal.current) return
      terminal.current = true
      setPhase(type)
      publish(type, '', '', code)
    },
    [publish]
  )

  const solved = useCallback(
    (token: string, kind: string) => {
      if (!active.current || terminal.current || verified.current) return
      if (Date.now() >= deadline.current) {
        finish('expired')
        return
      }
      if (
        typeof token !== 'string' ||
        !token ||
        new TextEncoder().encode(token).byteLength > 8192
      ) {
        finish('error', 'invalid_token')
        return
      }
      verified.current = true
      setPhase('verified')
      publish('verified', token, kind)
    },
    [finish, publish]
  )
  const onTurnstileVerify = useCallback(
    (token: string) => solved(token, 'turnstile'),
    [solved]
  )
  const onCapVerify = useCallback(
    (token: string) => solved(token, 'cap'),
    [solved]
  )
  // Turnstile calls expire and error together on load failures; prefer error.
  const onExpire = useCallback(() => {
    queueMicrotask(() => finish('expired'))
  }, [finish])
  const onError = useCallback(
    () => finish('error', 'verification_failed'),
    [finish]
  )
  const onInteraction = useCallback(() => {
    if (
      !background ||
      !active.current ||
      terminal.current ||
      verified.current ||
      interactionPublished.current
    ) {
      return
    }
    if (Date.now() >= deadline.current) {
      finish('expired')
      return
    }
    interactionPublished.current = true
    publish('interaction')
  }, [background, finish, publish])

  useEffect(() => {
    active.current = true
    deadline.current = Date.now() + 120000
    const controller = new AbortController()
    const timeout = window.setTimeout(() => finish('expired'), 120000)
    void fetch('/api/status', {
      credentials: 'omit',
      cache: 'no-store',
      referrerPolicy: 'no-referrer',
      signal: controller.signal,
    })
      .then(async (response) => {
        if (!response.ok) throw new Error('configuration_unavailable')
        const result = await response.json()
        if (controller.signal.aborted || !active.current || terminal.current) {
          return
        }
        if (result?.success !== true || !result.data) {
          throw new Error('configuration_unavailable')
        }
        const status = result.data
        const turnstile = status.turnstile_check === true
        if (
          !turnstile &&
          (status.tencent_captcha_enabled === true ||
            status.aliyun_captcha_enabled === true)
        ) {
          finish('error', 'provider_unsupported')
          return
        }
        const cap = !turnstile && status.cap_check === true
        if (
          turnstile &&
          (typeof status.turnstile_site_key !== 'string' ||
            !status.turnstile_site_key)
        ) {
          throw new Error('configuration_unavailable')
        }
        setConfiguration({
          turnstile,
          cap,
          siteKey: turnstile ? status.turnstile_site_key : '',
        })
        if (!turnstile && !cap && !verified.current) {
          verified.current = true
          setPhase('verified')
          publish('verified')
        }
      })
      .catch(() => {
        if (!controller.signal.aborted) {
          finish('error', 'configuration_unavailable')
        }
      })
    return () => {
      active.current = false
      controller.abort()
      window.clearTimeout(timeout)
    }
  }, [finish, publish])

  const widget: HumanVerificationWidgetState = {
    scope,
    generation: 0,
    turnstileEnabled: configuration?.turnstile ?? false,
    turnstileSiteKey: configuration?.siteKey ?? '',
    capEnabled: configuration?.cap ?? false,
    capApiEndpoint: '/api/cap/',
    externalProvider: null,
    externalAppId: '',
    externalSceneId: '',
    externalPrefix: '',
    externalRegion: '',
    onExternalVerify: onError,
    onExternalExpire: onExpire,
    onExternalError: onError,
    onTurnstileVerify,
    onTurnstileExpire: onExpire,
    onTurnstileError: onError,
    onCapVerify,
    onCapExpire: onExpire,
    onCapError: onError,
  }
  const message = {
    waiting: 'Please complete the human verification',
    verified: "You're a human",
    error: 'Human verification failed, please try again',
    expired: 'Human verification failed, please try again',
  }[phase]
  const verification = phase !== 'error' && phase !== 'expired' && (
    <HumanVerification
      verification={{ widget }}
      turnstileAppearance={background ? 'interaction-only' : undefined}
      onTurnstileInteraction={background ? onInteraction : undefined}
    />
  )
  if (background) {
    return (
      <main className='bg-background mx-auto w-full max-w-md p-2'>
        {verification}
      </main>
    )
  }
  return (
    <main className='mx-auto flex min-h-screen max-w-md flex-col justify-center gap-4 p-6'>
      <img src='/maple-logo.svg' alt='MapleAI' className='size-9 self-center' />
      <h1 className='text-center text-lg font-semibold'>{props.heading}</h1>
      {verification}
      <p
        role={phase === 'error' || phase === 'expired' ? 'alert' : 'status'}
        className='text-muted-foreground text-center text-sm'
      >
        {t(message)}
      </p>
    </main>
  )
}

/** Public isolated entry: no Router, app session, password or token-store imports. */
export function AppHumanCheckPage(props: { search?: string }) {
  const { t } = useTranslation()
  const heading = t('Human verification')
  useEffect(() => {
    document.title = `MapleAI · ${heading}`
  }, [heading])
  const request = requestContext(props.search ?? location.search)
  if (!request || !bridgeAvailable()) {
    return (
      <main className='p-6'>
        <p role='alert'>
          {t(
            request
              ? 'Open this verification page from the app.'
              : 'Invalid parameters'
          )}
        </p>
      </main>
    )
  }
  return (
    <HumanCheckRound
      key={`${request.scope}:${request.nonce}:${request.background}`}
      request={request}
      heading={heading}
    />
  )
}
