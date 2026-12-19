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
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { GroupBadge, GroupMultiplierBadge } from '@/components/group-badge'
import {
  formatDisplayMultiplier,
  getDisplayMultiplier,
} from '@/features/home/lib/real-multiplier'
import { toIntlLocale } from '@/i18n/languages'
import { cn } from '@/lib/utils'
import { useSystemConfigStore } from '@/stores/system-config-store'

export type GroupRatio = number | string | null | undefined

export const AUTO_GROUP_FRAME_CLASS_NAME =
  'border-primary/40 relative overflow-visible border shadow-sm shadow-primary/10'

type AutoGroupFlowBorderProps = {
  shouldReduceMotion: boolean
  appearance?: 'default' | 'subtle'
}

export function AutoGroupFlowBorder(props: AutoGroupFlowBorderProps) {
  if (props.shouldReduceMotion) return null

  return (
    <span
      aria-hidden='true'
      data-auto-group-flow-border='true'
      className={cn(
        'auto-group-flow-border pointer-events-none absolute -inset-px',
        props.appearance === 'subtle' && 'auto-group-flow-border-subtle'
      )}
    />
  )
}

type AutoGroupFrameProps = {
  children: ReactNode
  className?: string
  effect: 'badge' | 'ratio'
  shouldReduceMotion: boolean
}

export function AutoGroupFrame(props: AutoGroupFrameProps) {
  return (
    <span
      data-auto-group-frame='true'
      data-auto-group-effect={props.effect}
      className={cn(
        AUTO_GROUP_FRAME_CLASS_NAME,
        'inline-flex max-w-full shrink-0 rounded-4xl p-px',
        props.className
      )}
    >
      <AutoGroupFlowBorder shouldReduceMotion={props.shouldReduceMotion} />
      {props.children}
    </span>
  )
}

type GroupRatioBadgeProps = {
  platform?: string
  isAuto?: boolean
  ratio: GroupRatio
  originalRatio?: number
  shouldReduceMotion?: boolean
}

export function GroupRatioBadge(props: GroupRatioBadgeProps) {
  const { t, i18n } = useTranslation()
  useSystemConfigStore((state) => state.config.currency)
  const ratio =
    typeof props.ratio === 'number'
      ? getDisplayMultiplier({ vendor_name: props.platform }, props.ratio)
      : undefined
  const originalRatio =
    typeof props.originalRatio === 'number'
      ? getDisplayMultiplier(
          { vendor_name: props.platform },
          props.originalRatio
        )
      : undefined

  if (props.ratio === undefined || props.ratio === null || props.ratio === '') {
    return null
  }

  return (
    <GroupMultiplierBadge
      originalRatio={props.isAuto ? undefined : originalRatio}
      ratio={ratio}
      label={
        typeof props.ratio === 'number'
          ? `${formatDisplayMultiplier({ vendor_name: props.platform }, props.ratio, toIntlLocale(i18n.resolvedLanguage || i18n.language))} ${t('Multiplier')}`
          : t('Auto')
      }
      className={cn(
        'shrink-0 whitespace-nowrap tabular-nums',
        props.isAuto &&
          'overflow-visible rounded-md border-primary/30 bg-primary/10 text-primary'
      )}
    >
      {props.isAuto && (
        <AutoGroupFlowBorder
          appearance='subtle'
          shouldReduceMotion={props.shouldReduceMotion ?? false}
        />
      )}
    </GroupMultiplierBadge>
  )
}

export function AutoGroupBadge(props: { shouldReduceMotion: boolean }) {
  return (
    <AutoGroupFrame
      effect='badge'
      shouldReduceMotion={props.shouldReduceMotion}
    >
      <GroupBadge group='auto' />
    </AutoGroupFrame>
  )
}
