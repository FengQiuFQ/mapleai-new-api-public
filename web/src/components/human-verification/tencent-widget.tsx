/* Adapted from kiss-kedaya/sub2api 77003c18e57a67d0236a7d418f176df52feb1c98; AGPL-3.0. */
import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

import {
  loadTencentCaptcha,
  normalizeTencentCaptchaRegion,
} from './tencent-sdk'

export function TencentWidget({
  appId,
  region,
  onVerify,
  onExpire,
  onError,
}: {
  appId: string
  region: string
  onVerify: (token: string, randstr: string) => void
  onExpire: () => void
  onError: () => void
}) {
  const { t, i18n } = useTranslation()
  const container = useRef<HTMLDivElement>(null)
  const start = useRef<() => void>(() => {})
  const [state, setState] = useState<'idle' | 'loading' | 'verified'>('idle')
  const international = normalizeTencentCaptchaRegion(region) === 'intl'
  const trigger = useCallback(() => start.current(), [])

  useEffect(() => {
    let active = true
    let serial = 0
    let instance: { show(): void; destroy(): void } | undefined
    let timer: ReturnType<typeof setTimeout> | undefined
    const begin = async () => {
      const request = ++serial
      let settled = false
      instance?.destroy()
      instance = undefined
      clearTimeout(timer)
      setState('loading')
      try {
        const SDK = await loadTencentCaptcha(
          normalizeTencentCaptchaRegion(region)
        )
        if (!active || request !== serial) return
        const result = (value: {
          ret: number
          ticket?: string | null
          randstr?: string | null
          errorCode?: number
        }) => {
          if (!active || request !== serial || settled) return
          settled = true
          const token = value.ticket?.trim() ?? ''
          const randstr = value.randstr?.trim() ?? ''
          if (value.ret === 2) {
            setState('idle')
            onExpire()
          } else if (
            value.ret !== 0 ||
            value.errorCode !== undefined ||
            !token ||
            !randstr ||
            token.startsWith('trerror_')
          ) {
            setState('idle')
            onError()
          } else {
            setState('verified')
            onVerify(token, randstr)
            timer = setTimeout(
              () => {
                if (active && request === serial) {
                  onExpire()
                  setState('idle')
                }
              },
              4 * 60 * 1000
            )
          }
          if (!international) {
            instance?.destroy()
            instance = undefined
          }
        }
        const options = {
          userLanguage: i18n.language.startsWith('zh') ? 'zh-cn' : 'en',
          enableAutoCheck: false,
          type: 'popup',
        }
        if (international) {
          if (!container.current) throw new Error('Captcha container missing')
          instance = new SDK(container.current, appId, result, options)
        } else {
          instance = new SDK(appId, result, options)
        }
        instance.show()
      } catch {
        if (active && request === serial) {
          setState('idle')
          onError()
        }
      }
    }
    start.current = () => {
      void begin()
    }
    if (international) void begin()
    return () => {
      active = false
      serial++
      clearTimeout(timer)
      instance?.destroy()
      start.current = () => {}
    }
  }, [appId, region, international, i18n.language, onVerify, onExpire, onError])

  return (
    <div className='grid gap-2'>
      {international && (
        <div ref={container} className='flex min-h-[60px] justify-center' />
      )}
      {(!international || state === 'idle') && (
        <Button
          type='button'
          variant='outline'
          onClick={trigger}
          disabled={state !== 'idle'}
        >
          {t(
            {
              idle: 'Click to verify',
              loading: 'Verifying...',
              verified: 'Verification complete',
            }[state]
          )}
        </Button>
      )}
    </div>
  )
}
