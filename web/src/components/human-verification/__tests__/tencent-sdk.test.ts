/* Copyright (C) 2023-2026 QuantumNous. AGPL-3.0-or-later. */
import { afterEach, expect, it, vi } from 'vitest'

import {
  loadTencentCaptcha,
  resetTencentCaptchaLoaderForTest,
} from '../tencent-sdk'

afterEach(() => {
  delete window.TencentCaptcha
  delete window.TCaptchaGlobal
  document
    .querySelectorAll('script[src*="turing.captcha.qcloud.com/"]')
    .forEach((script) => script.remove())
  resetTencentCaptchaLoaderForTest()
  vi.clearAllTimers()
  vi.useRealTimers()
})

it('bounds a stalled SDK load and permits a fresh attempt after timeout', async () => {
  vi.useFakeTimers()
  const pending = loadTencentCaptcha('cn')
  const rejected = expect(pending).rejects.toThrow('SDK is unavailable')
  const first = document.querySelector('script[src*="TJCaptcha.js"]')
  expect(first).not.toBeNull()
  await vi.advanceTimersByTimeAsync(15000)
  await rejected
  expect(first?.isConnected).toBe(false)
  const retry = loadTencentCaptcha('cn')
  class SDK {
    show() {}
    destroy() {}
  }
  window.TencentCaptcha = SDK
  document
    .querySelector('script[src*="TJCaptcha.js"]')
    ?.dispatchEvent(new Event('load'))
  await expect(retry).resolves.toBe(SDK)
})

it('rejects a conflicting concurrent region without injecting another SDK', async () => {
  const pending = loadTencentCaptcha('cn')
  const rejected = expect(pending).rejects.toThrow('SDK is unavailable')
  await expect(loadTencentCaptcha('intl')).rejects.toThrow('region changed')
  expect(
    document.querySelectorAll('script[src*="turing.captcha.qcloud.com/"]')
  ).toHaveLength(1)
  document
    .querySelector('script[src*="TJCaptcha.js"]')
    ?.dispatchEvent(new Event('error'))
  await rejected
})

it('checks the live global region after another script replaces the loaded SDK', async () => {
  const pending = loadTencentCaptcha('cn')
  class SDK {
    show() {}
    destroy() {}
  }
  window.TencentCaptcha = SDK
  document
    .querySelector('script[src*="TJCaptcha.js"]')
    ?.dispatchEvent(new Event('load'))
  await pending
  window.TCaptchaGlobal = true
  await expect(loadTencentCaptcha('cn')).rejects.toThrow('region changed')
})
