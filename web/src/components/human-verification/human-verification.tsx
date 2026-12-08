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
import { lazy, Suspense } from 'react'

import { Turnstile } from '@/components/turnstile'
import { cn } from '@/lib/utils'

import type { HumanVerificationState } from './use-human-verification'

const TencentWidget = lazy(() =>
  import('./tencent-widget').then((module) => ({
    default: module.TencentWidget,
  }))
)
const AliyunWidget = lazy(() =>
  import('./aliyun-widget').then((module) => ({ default: module.AliyunWidget }))
)

const CapWidget = lazy(() =>
  import('./cap-widget').then((module) => ({ default: module.CapWidget }))
)

interface HumanVerificationProps {
  verification: Pick<HumanVerificationState, 'widget'>
  className?: string
  turnstileAppearance?: 'always' | 'interaction-only'
  onTurnstileInteraction?: () => void
}

/** Renders the same single provider selected by the protected server routes. */
export function HumanVerification(props: HumanVerificationProps) {
  const widget = props.verification.widget
  const generation = widget.generation

  if (
    !widget.turnstileEnabled &&
    !widget.capEnabled &&
    !widget.externalProvider
  ) {
    return null
  }
  const showCap = widget.capEnabled && !widget.turnstileEnabled

  return (
    <div className={cn('grid gap-2', props.className)}>
      {widget.turnstileEnabled && (
        <Turnstile
          key={`${widget.scope}:${generation}`}
          siteKey={widget.turnstileSiteKey}
          action={widget.scope}
          onVerify={widget.onTurnstileVerify}
          onExpire={widget.onTurnstileExpire}
          onError={widget.onTurnstileError}
          appearance={props.turnstileAppearance}
          onBeforeInteractive={props.onTurnstileInteraction}
        />
      )}
      {widget.externalProvider && (
        <Suspense fallback={<div className='min-h-[44px]' />}>
          {widget.externalProvider === 'tencent' ? (
            <TencentWidget
              key={`${widget.scope}:${generation}`}
              appId={widget.externalAppId}
              region={widget.externalRegion}
              onVerify={widget.onExternalVerify}
              onExpire={widget.onExternalExpire}
              onError={widget.onExternalError}
            />
          ) : (
            <AliyunWidget
              key={`${widget.scope}:${generation}`}
              sceneId={widget.externalSceneId}
              prefix={widget.externalPrefix}
              region={widget.externalRegion}
              onVerify={widget.onExternalVerify}
              onExpire={widget.onExternalExpire}
              onError={widget.onExternalError}
            />
          )}
        </Suspense>
      )}
      {showCap && (
        <Suspense
          fallback={
            <div data-testid='cap-widget-loading' className='min-h-[58px]' />
          }
        >
          <CapWidget
            key={`${widget.scope}:${generation}`}
            endpoint={`${widget.capApiEndpoint}${widget.scope}/`}
            onVerify={widget.onCapVerify}
            onExpire={widget.onCapExpire}
            onError={widget.onCapError}
          />
        </Suspense>
      )}
    </div>
  )
}
