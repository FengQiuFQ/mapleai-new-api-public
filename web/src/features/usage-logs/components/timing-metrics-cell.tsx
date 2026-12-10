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
import { CircleAlert } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import {
  dotColorMap,
  textColorMap,
  type StatusVariant,
} from '@/components/status-badge'
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { cn } from '@/lib/utils'

import {
  formatTimingDuration,
  getFirstResponseTimeColor,
  getResponseTimeColor,
} from '../lib/format'
import {
  getDurationMilliseconds,
  getPostFirstTokenRate,
} from '../lib/throughput'
import type { LogOtherData } from '../types'

const timingTextColorMap: Record<StatusVariant, string> = {
  ...textColorMap,
  success: 'text-(--service-healthy)',
  warning: 'text-(--service-unstable)',
}

const barColorMap: Record<StatusVariant, string> = {
  ...dotColorMap,
  success: 'bg-(--service-healthy)',
  warning: 'bg-(--service-unstable)',
}

interface TimingMetricsCellProps {
  useTimeSec: number
  durationMs?: number
  completionTokens: number
  frtMs?: number
  isStream: boolean
  className?: string
  /**
   * `bar` (default) draws a full-height color segment beside the labels,
   * matching the dense desktop table. `dot` swaps that segment for small
   * status dots inline with each label, matching the lighter-weight status
   * indicator used elsewhere on the mobile card.
   */
  indicator?: 'bar' | 'dot'
  compact?: boolean
}

export function TimingMetricsCell(props: TimingMetricsCellProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const indicator = props.indicator ?? 'bar'
  const showFirstToken = props.isStream
  const firstTokenSeconds =
    props.frtMs != null && Number.isFinite(props.frtMs) && props.frtMs >= 0
      ? props.frtMs / 1000
      : null
  const firstTokenVariant: StatusVariant =
    firstTokenSeconds == null
      ? 'neutral'
      : getFirstResponseTimeColor(firstTokenSeconds)
  const durationMs = getDurationMilliseconds(props.useTimeSec, props.durationMs)
  const totalTimeVariant = getResponseTimeColor(durationMs / 1000)
  const firstTokenLabel =
    firstTokenSeconds == null
      ? t('N/A')
      : formatTimingDuration(firstTokenSeconds * 1000, locale)
  const totalTimeLabel = formatTimingDuration(durationMs, locale)
  const generationRate = props.isStream
    ? getPostFirstTokenRate(
        props.completionTokens,
        props.frtMs,
        props.useTimeSec,
        props.durationMs
      )
    : null

  const labels = (
    <span
      className={cn(
        'grid min-h-8 min-w-0 grid-cols-[max-content_max-content] items-center gap-x-1.5 gap-y-0.5 text-xs leading-tight',
        props.compact && 'flex min-h-0 flex-wrap items-center gap-x-2.5 gap-y-1'
      )}
    >
      {showFirstToken && (
        <span
          className={cn(
            'contents',
            props.compact && 'flex items-center gap-1.5'
          )}
        >
          <span className='text-muted-foreground inline-flex shrink-0 items-center gap-1.5'>
            {indicator === 'dot' && (
              <span
                aria-hidden
                className={cn(
                  'size-1.5 shrink-0 rounded-full',
                  barColorMap[firstTokenVariant]
                )}
              />
            )}
            {t('First token')}
          </span>
          <span
            className={cn(
              'text-right tabular-nums',
              timingTextColorMap[firstTokenVariant]
            )}
          >
            {firstTokenLabel}
          </span>
        </span>
      )}
      <span
        className={cn('contents', props.compact && 'flex items-center gap-1.5')}
      >
        <span className='text-muted-foreground inline-flex shrink-0 items-center gap-1.5'>
          {indicator === 'dot' && (
            <span
              aria-hidden
              className={cn(
                'size-1.5 shrink-0 rounded-full',
                barColorMap[totalTimeVariant]
              )}
            />
          )}
          {t('Duration')}
        </span>
        <span
          className={cn(
            'text-right tabular-nums',
            timingTextColorMap[totalTimeVariant]
          )}
        >
          {totalTimeLabel}
        </span>
      </span>
      {generationRate !== null && (
        <span
          className={cn(
            'contents',
            props.compact && 'flex items-center gap-1.5'
          )}
        >
          <span className='text-muted-foreground shrink-0'>
            {t('After first token')}
          </span>
          <span className='text-info text-right tabular-nums'>
            {formatNumber(generationRate, locale)} t/s
          </span>
        </span>
      )}
    </span>
  )

  if (indicator === 'dot') {
    return (
      <span className={cn('flex items-stretch', props.className)}>
        {labels}
      </span>
    )
  }

  return (
    <span className={cn('flex items-stretch gap-2', props.className)}>
      <span
        aria-hidden
        className={cn(
          'flex w-1 shrink-0 flex-col overflow-hidden rounded-full',
          !showFirstToken && barColorMap[totalTimeVariant]
        )}
      >
        {showFirstToken && (
          <>
            <span className={cn('flex-1', barColorMap[firstTokenVariant])} />
            <span className={cn('flex-1', barColorMap[totalTimeVariant])} />
          </>
        )}
      </span>
      {labels}
    </span>
  )
}

interface StreamTpsCellProps {
  isStream: boolean
  compact?: boolean
  /** Task logs are asynchronous jobs; stream vs non-stream does not apply. */
  isTask?: boolean
  /** The task request returned its result inline, so it is a synchronous call. */
  isSyncTask?: boolean
  tokensPerSecond?: number | null
  streamStatus?: LogOtherData['stream_status']
  className?: string
}

export function StreamTpsCell(props: StreamTpsCellProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const showStreamError =
    props.isStream && props.streamStatus && props.streamStatus.status !== 'ok'
  const hasRate =
    props.tokensPerSecond != null &&
    Number.isFinite(props.tokensPerSecond) &&
    props.tokensPerSecond > 0
  let streamLabel = props.isStream ? t('Stream') : t('Non-stream')
  if (props.isTask) {
    streamLabel = props.isSyncTask ? t('Sync') : t('Async')
  }

  return (
    <div
      className={cn(
        'flex shrink-0 flex-col items-start justify-center gap-0.5 text-xs leading-tight',
        props.compact && 'flex-row flex-wrap items-center gap-1.5',
        props.className
      )}
    >
      <span
        className={cn(
          'inline-flex items-center gap-1 font-medium',
          props.isStream ? 'text-info' : 'text-muted-foreground'
        )}
      >
        {streamLabel}
        {showStreamError && (
          <TooltipProvider>
            <Tooltip>
              <TooltipTrigger
                render={<CircleAlert className='text-destructive size-3' />}
              />
              <TooltipContent>
                <div className='space-y-0.5 text-xs'>
                  <p>
                    {t('Stream Status')}: {t('Error')}
                  </p>
                  <p>{props.streamStatus?.end_reason || 'unknown'}</p>
                  {(props.streamStatus?.error_count ?? 0) > 0 && (
                    <p>
                      {t('Soft Errors')}: {props.streamStatus?.error_count}
                    </p>
                  )}
                </div>
              </TooltipContent>
            </Tooltip>
          </TooltipProvider>
        )}
      </span>
      {hasRate && (
        <span className='text-muted-foreground/60 px-0.5 tabular-nums'>
          {formatNumber(props.tokensPerSecond, locale)} t/s
        </span>
      )}
    </div>
  )
}
