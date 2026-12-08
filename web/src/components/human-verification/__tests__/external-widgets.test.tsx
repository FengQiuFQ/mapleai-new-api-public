/* Copyright (C) 2023-2026 QuantumNous. AGPL-3.0-or-later. */
import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { AliyunWidget } from '../aliyun-widget'
import {
  type TencentCaptchaResult,
  resetTencentCaptchaLoaderForTest,
} from '../tencent-sdk'
import { TencentWidget } from '../tencent-widget'
import { renderVerifiedForm } from './fixtures'

afterEach(() => {
  delete window.TencentCaptcha
  delete window.TCaptchaGlobal
  delete window.initAliyunCaptcha
  delete window.AliyunCaptchaConfig
  resetTencentCaptchaLoaderForTest()
  vi.restoreAllMocks()
})

function installTencent() {
  const results: Array<(value: TencentCaptchaResult) => void> = []
  const argumentsList: unknown[][] = []
  const destroy = vi.fn()
  class Fixture {
    constructor(...args: unknown[]) {
      argumentsList.push(args)
      const callback = args.find((arg) => typeof arg === 'function')
      if (typeof callback === 'function') {
        results.push((value) => callback(value))
      }
    }
    show() {}
    destroy = destroy
  }
  vi.stubGlobal('TencentCaptcha', Fixture)
  return { results, argumentsList, destroy }
}

describe('external captcha widgets', () => {
  it('uses the domestic constructor and ignores callbacks after unmount', async () => {
    const sdk = installTencent()
    const verify = vi.fn()
    const error = vi.fn()
    const view = render(
      <TencentWidget
        appId='123'
        region='cn'
        onVerify={verify}
        onExpire={vi.fn()}
        onError={error}
      />
    )
    await userEvent
      .setup()
      .click(screen.getByRole('button', { name: 'Click to verify' }))
    await waitFor(() => expect(sdk.results).toHaveLength(1))
    expect(sdk.argumentsList[0][0]).toBe('123')
    act(() =>
      sdk.results[0]({ ret: 0, ticket: 'trerror_fixture', randstr: 'rand' })
    )
    expect(verify).not.toHaveBeenCalled()
    expect(error).toHaveBeenCalledOnce()
    view.unmount()
    act(() => sdk.results[0]({ ret: 0, ticket: 'late', randstr: 'late' }))
    expect(verify).not.toHaveBeenCalled()
    expect(sdk.destroy).toHaveBeenCalled()
  })

  it('uses the international DOM container and preserves a single submitted proof', async () => {
    const sdk = installTencent()
    window.TCaptchaGlobal = true
    vi.spyOn(api, 'post').mockResolvedValue({
      data: { success: true },
    } as never)
    renderVerifiedForm({
      tencent_captcha_enabled: true,
      tencent_captcha_app_id: '123',
      tencent_captcha_region: 'intl',
      aliyun_captcha_enabled: true,
    })
    await waitFor(() => expect(sdk.results).toHaveLength(1))
    expect(sdk.argumentsList[0][0]).toBeInstanceOf(HTMLElement)
    expect(sdk.argumentsList[0][1]).toBe('123')
    act(() =>
      sdk.results[0]({ ret: 0, ticket: 'ticket-one', randstr: 'rand-one' })
    )
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Submit' }))
    await waitFor(() => expect(api.post).toHaveBeenCalledOnce())
    expect(vi.mocked(api.post).mock.calls[0][2]?.headers).toEqual({
      'X-Captcha-Token': 'ticket-one',
      'X-Captcha-Randstr': 'rand-one',
    })
    act(() =>
      sdk.results[0]({ ret: 0, ticket: 'late-retired-ticket', randstr: 'late' })
    )
    await user.click(screen.getByRole('button', { name: 'Submit' }))
    expect(api.post).toHaveBeenCalledOnce()
  })

  it('accepts only the first callback result of a Tencent attempt', async () => {
    const sdk = installTencent()
    const verify = vi.fn()
    const expire = vi.fn()
    const error = vi.fn()
    render(
      <TencentWidget
        appId='123'
        region='cn'
        onVerify={verify}
        onExpire={expire}
        onError={error}
      />
    )
    await userEvent
      .setup()
      .click(screen.getByRole('button', { name: 'Click to verify' }))
    await waitFor(() => expect(sdk.results).toHaveLength(1))
    act(() => {
      sdk.results[0]({ ret: 0, ticket: 'ticket-one', randstr: 'rand-one' })
      sdk.results[0]({ ret: 0, ticket: 'ticket-two', randstr: 'rand-two' })
      sdk.results[0]({ ret: 2 })
    })
    expect(verify).toHaveBeenCalledExactlyOnceWith('ticket-one', 'rand-one')
    expect(expire).not.toHaveBeenCalled()
    expect(error).not.toHaveBeenCalled()
  })

  it('accepts Aliyun proof once and retires SDK instance and popup on unmount', async () => {
    let options:
      | Parameters<NonNullable<typeof window.initAliyunCaptcha>>[0]
      | undefined
    const destroy = vi.fn()
    window.initAliyunCaptcha = (value) => {
      options = value
      value.getInstance({ destroy })
    }
    const verify = vi.fn()
    const view = render(
      <AliyunWidget
        sceneId='scene'
        prefix='prefix'
        region='sgp'
        onVerify={verify}
        onExpire={vi.fn()}
        onError={vi.fn()}
      />
    )
    await userEvent
      .setup()
      .click(screen.getByRole('button', { name: 'Click to verify' }))
    await waitFor(() => expect(options).toBeDefined())
    expect(options?.SceneId).toBe('scene')
    act(() => {
      options?.captchaVerifyCallback('param-one')
    })
    act(() => {
      options?.captchaVerifyCallback('param-two')
    })
    expect(verify).toHaveBeenCalledExactlyOnceWith('param-one')
    const popup = document.createElement('div')
    popup.id = 'aliyunCaptcha-window-popup'
    document.body.appendChild(popup)
    view.unmount()
    expect(destroy).toHaveBeenCalledOnce()
    expect(popup.isConnected).toBe(false)
    act(() => {
      options?.captchaVerifyCallback('late-param')
    })
    expect(verify).toHaveBeenCalledOnce()
  })
})
