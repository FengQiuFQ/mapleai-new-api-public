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
import { useQueryClient } from '@tanstack/react-query'
import { useCallback, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { useStatus } from '@/hooks/use-status'
import { STATUS_QUERY_KEY } from '@/lib/status-query'

import {
  buildHumanVerificationRequest,
  DEFAULT_CAP_API_ENDPOINT,
  getHumanCheckCode,
  type HumanCheckCode,
  type HumanVerificationRequest,
  type HumanVerificationScope,
  type HumanVerificationTokens,
} from './request'

/** Everything `<HumanVerification>` needs to render the enabled verifiers. */
export interface HumanVerificationWidgetState {
  scope: HumanVerificationScope
  /** Bumped by `reset()`; every bump mounts fresh widgets. */
  generation: number
  turnstileEnabled: boolean
  turnstileSiteKey: string
  capEnabled: boolean
  externalProvider: 'tencent' | 'aliyun' | null
  externalAppId: string
  externalSceneId: string
  externalPrefix: string
  externalRegion: string
  onExternalVerify: (token: string, randstr?: string) => void
  onExternalExpire: () => void
  onExternalError: () => void
  capApiEndpoint: string
  onTurnstileVerify: (token: string) => void
  onTurnstileExpire: () => void
  onTurnstileError: () => void
  onCapVerify: (token: string) => void
  onCapExpire: () => void
  onCapError: (code: string) => void
}

export interface HumanVerificationState {
  /** At least one verifier is enabled. */
  required: boolean
  /** Every enabled verifier holds a token. */
  ready: boolean
  tokens: HumanVerificationTokens
  /** Query params and headers that carry the current tokens. */
  request: HumanVerificationRequest
  /** Report a missing token to the user; returns whether the form may submit. */
  validate: () => boolean
  /** Drop the tokens and mount fresh widgets; call after every submission. */
  reset: () => void
  /**
   * Inspect a failed response or error. Returns its human-check code, and
   * refreshes the cached site status, which may predate a verifier being
   * switched on or off.
   */
  handleFailure: (result: unknown) => HumanCheckCode | null
  widget: HumanVerificationWidgetState
}

/**
 * State of the selected human verifier for one action. Turnstile takes
 * precedence over Cap. Tokens are single-use, so call `reset()` after every
 * submission, successful or not.
 */
export function useHumanVerification(
  scope: HumanVerificationScope
): HumanVerificationState {
  const { t } = useTranslation()
  const { status } = useStatus()
  const queryClient = useQueryClient()
  const [turnstileToken, setTurnstileToken] = useState({ scope: '', value: '' })
  const [capToken, setCapToken] = useState({ scope: '', value: '' })
  const [generation, setGeneration] = useState(0)
  const [externalToken, setExternalToken] = useState({
    scope: '',
    provider: '',
    value: '',
    randstr: '',
  })

  const turnstileSiteKey = status?.turnstile_site_key || ''
  const turnstileEnabled = status?.turnstile_check === true
  let externalProvider: 'tencent' | 'aliyun' | null = null
  if (!turnstileEnabled) {
    if (status?.tencent_captcha_enabled === true) externalProvider = 'tencent'
    else if (status?.aliyun_captcha_enabled === true) {
      externalProvider = 'aliyun'
    }
  }
  const capEnabled =
    !turnstileEnabled && !externalProvider && status?.cap_check === true
  const capApiEndpoint =
    typeof status?.cap_api_endpoint === 'string' && status.cap_api_endpoint
      ? status.cap_api_endpoint
      : DEFAULT_CAP_API_ENDPOINT

  // A challenge proof is usable only for the action it was solved for.
  const turnstile =
    turnstileEnabled && turnstileToken.scope === scope
      ? turnstileToken.value
      : ''
  const cap = capEnabled && capToken.scope === scope ? capToken.value : ''
  const external =
    externalProvider &&
    externalToken.scope === scope &&
    externalToken.provider === externalProvider
      ? externalToken.value
      : ''
  const randstr = external ? externalToken.randstr : ''
  const ready =
    (!turnstileEnabled || !!turnstile) &&
    (!capEnabled || !!cap) &&
    (!externalProvider || !!external)
  const tokens = useMemo(
    () => ({ turnstile, cap, external, randstr }),
    [turnstile, cap, external, randstr]
  )
  const request = useMemo(() => buildHumanVerificationRequest(tokens), [tokens])

  const validate = useCallback(() => {
    if (ready) return true
    toast.info(t('Please wait a moment, human check is initializing...'))
    return false
  }, [ready, t])

  const reset = useCallback(() => {
    setTurnstileToken({ scope: '', value: '' })
    setCapToken({ scope: '', value: '' })
    setExternalToken({ scope: '', provider: '', value: '', randstr: '' })
    setGeneration((current) => current + 1)
  }, [])

  const refreshStatus = useCallback(() => {
    void queryClient.invalidateQueries({ queryKey: STATUS_QUERY_KEY })
  }, [queryClient])

  const handleFailure = useCallback(
    (result: unknown) => {
      const code = getHumanCheckCode(result)
      if (code) refreshStatus()
      return code
    },
    [refreshStatus]
  )

  const onTurnstileVerify = useCallback(
    (value: string) => setTurnstileToken({ scope, value }),
    [scope]
  )
  const onTurnstileExpire = useCallback(
    () => setTurnstileToken({ scope: '', value: '' }),
    []
  )
  const onTurnstileError = useCallback(() => {
    onTurnstileExpire()
    toast.error(
      t('Human verification is temporarily unavailable, please try again later')
    )
    refreshStatus()
  }, [onTurnstileExpire, refreshStatus, t])
  const onCapVerify = useCallback(
    (value: string) => setCapToken({ scope, value }),
    [scope]
  )
  const onCapExpire = useCallback(
    () => setCapToken({ scope: '', value: '' }),
    []
  )

  const onExternalVerify = useCallback(
    (value: string, randstr = '') =>
      setExternalToken({
        scope,
        provider: externalProvider ?? '',
        value,
        randstr,
      }),
    [scope, externalProvider]
  )
  const onExternalExpire = useCallback(
    () => setExternalToken({ scope: '', provider: '', value: '', randstr: '' }),
    []
  )
  const onExternalError = useCallback(() => {
    onExternalExpire()
    toast.error(
      t('Human verification is temporarily unavailable, please try again later')
    )
    refreshStatus()
  }, [onExternalExpire, refreshStatus, t])

  return {
    required: turnstileEnabled || capEnabled || !!externalProvider,
    ready,
    tokens,
    request,
    validate,
    reset,
    handleFailure,
    widget: {
      scope,
      generation,
      turnstileEnabled,
      turnstileSiteKey,
      capEnabled,
      externalProvider,
      externalAppId: String(status?.tencent_captcha_app_id ?? ''),
      externalSceneId: String(status?.aliyun_captcha_scene_id ?? ''),
      externalPrefix: String(status?.aliyun_captcha_prefix ?? ''),
      externalRegion: String(
        (externalProvider === 'tencent'
          ? status?.tencent_captcha_region
          : status?.aliyun_captcha_region) ?? 'cn'
      ),
      onExternalVerify,
      onExternalExpire,
      onExternalError,
      capApiEndpoint,
      onTurnstileVerify,
      onTurnstileExpire,
      onTurnstileError,
      onCapVerify,
      onCapExpire,
      // A failing widget may mean the cached status is stale (Cap switched off).
      onCapError: refreshStatus,
    },
  }
}
