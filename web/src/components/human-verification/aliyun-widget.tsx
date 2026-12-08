/* Adapted from kiss-kedaya/sub2api 77003c18e57a67d0236a7d418f176df52feb1c98; AGPL-3.0. */
import { useEffect, useId, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

type AliyunInstance = { destroy?: () => void }
type AliyunOptions = {
  SceneId: string
  prefix: string
  mode: 'popup'
  element: string
  button: string
  captchaVerifyCallback: (param: string) => { captchaResult: boolean }
  onBizResultCallback: () => void
  getInstance: (value: AliyunInstance) => void
  language: string
}
declare global {
  interface Window {
    initAliyunCaptcha?: (options: AliyunOptions) => void
    AliyunCaptchaConfig?: { region: string; prefix: string }
  }
}
let scriptLoad: Promise<void> | undefined
let scriptConfiguration = ''
function loadAliyun(region: string, prefix: string) {
  const key = `${region}:${prefix}`
  if (
    (window.initAliyunCaptcha || scriptLoad) &&
    scriptConfiguration &&
    key !== scriptConfiguration
  ) {
    return Promise.reject(
      new Error('Captcha configuration changed; reload the page')
    )
  }
  if (window.initAliyunCaptcha) return Promise.resolve()
  if (scriptLoad) return scriptLoad
  scriptConfiguration = key
  window.AliyunCaptchaConfig = { region, prefix }
  scriptLoad = new Promise<void>((resolve, reject) => {
    const script = document.createElement('script')
    const timer = setTimeout(() => fail(), 15000)
    const fail = () => {
      clearTimeout(timer)
      script.remove()
      scriptLoad = undefined
      scriptConfiguration = ''
      reject(new Error('Captcha script unavailable'))
    }
    script.src =
      'https://o.alicdn.com/captcha-frontend/aliyunCaptcha/AliyunCaptcha.js'
    script.async = true
    script.addEventListener(
      'load',
      () => {
        if (!window.initAliyunCaptcha) {
          fail()
          return
        }
        clearTimeout(timer)
        resolve()
      },
      { once: true }
    )
    script.addEventListener('error', fail, { once: true })
    document.head.appendChild(script)
  })
  return scriptLoad
}
let retireAliyun: (() => void) | undefined

export function AliyunWidget({
  sceneId,
  prefix,
  region,
  onVerify,
  onExpire,
  onError,
}: {
  sceneId: string
  prefix: string
  region: string
  onVerify: (token: string) => void
  onExpire: () => void
  onError: () => void
}) {
  const { t, i18n } = useTranslation()
  const id = useId().replaceAll(':', '')
  const buttonId = `maple-aliyun-button-${id}`
  const elementId = `maple-aliyun-element-${id}`
  const [state, setState] = useState<'idle' | 'loading' | 'verified'>('idle')
  const click = useRef<() => void>(() => {})
  useEffect(() => {
    let active = true
    let opening = false
    let verified = false
    let serial = 0
    let instance: AliyunInstance | undefined
    let watch: ReturnType<typeof setInterval> | undefined
    let expiry: ReturnType<typeof setTimeout> | undefined
    const stop = () => {
      clearInterval(watch)
      watch = undefined
    }
    const release = () => {
      serial++
      opening = false
      verified = false
      stop()
      clearTimeout(expiry)
      instance?.destroy?.()
      instance = undefined
      if (retireAliyun === release) {
        document.querySelector('#aliyunCaptcha-window-popup')?.remove()
        document.querySelector('#aliyunCaptcha-mask')?.remove()
        retireAliyun = undefined
      }
      if (active) {
        setState('idle')
        onExpire()
      }
    }
    const begin = async () => {
      if (!active || opening || verified) return
      opening = true
      setState('loading')
      const request = ++serial
      try {
        await loadAliyun(region, prefix)
        if (!active || request !== serial) return
        retireAliyun?.()
        retireAliyun = release
        window.initAliyunCaptcha?.({
          SceneId: sceneId,
          prefix,
          mode: 'popup',
          element: `#${elementId}`,
          button: `#${buttonId}`,
          captchaVerifyCallback: (param) => {
            if (
              !active ||
              request !== serial ||
              verified ||
              !param ||
              param.length > 8192
            ) {
              return { captchaResult: false }
            }
            verified = true
            opening = false
            stop()
            setState('verified')
            onVerify(param)
            expiry = setTimeout(release, 4 * 60 * 1000)
            return { captchaResult: true }
          },
          onBizResultCallback: () => {},
          getInstance: (value) => {
            if (!active || request !== serial) {
              value.destroy?.()
              return
            }
            instance = value
          },
          language: i18n.language.startsWith('zh') ? 'cn' : 'en',
        })
        const began = Date.now()
        let seen = false
        watch = setInterval(() => {
          if (!active || request !== serial || verified) {
            stop()
            return
          }
          const popup = document.querySelector('#aliyunCaptcha-window-popup')
          const visible = !!popup && getComputedStyle(popup).display !== 'none'
          if (visible) seen = true
          else if (seen || Date.now() - began > 8000) release()
          else {
            document.querySelector<HTMLButtonElement>(`#${buttonId}`)?.click()
          }
        }, 300)
        document.querySelector<HTMLButtonElement>(`#${buttonId}`)?.click()
      } catch {
        if (active && request === serial) {
          opening = false
          setState('idle')
          onError()
        }
      }
    }
    click.current = () => {
      void begin()
    }
    return () => {
      active = false
      release()
      click.current = () => {}
    }
  }, [
    sceneId,
    prefix,
    region,
    buttonId,
    elementId,
    i18n.language,
    onVerify,
    onExpire,
    onError,
  ])
  return (
    <div className='grid gap-2'>
      <Button
        id={buttonId}
        type='button'
        variant='outline'
        disabled={state === 'verified'}
        onClick={() => {
          if (state !== 'loading') click.current()
        }}
      >
        {t(
          {
            idle: 'Click to verify',
            loading: 'Verifying...',
            verified: 'Verification complete',
          }[state]
        )}
      </Button>
      <div id={elementId} />
    </div>
  )
}
