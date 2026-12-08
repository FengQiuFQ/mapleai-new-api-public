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
import { useEffect, useRef, useState, type KeyboardEvent } from 'react'
import { useTranslation } from 'react-i18next'

import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { formatLatency } from '@/features/performance-metrics/lib/format'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber, formatPercent } from '@/lib/format'
import { cn } from '@/lib/utils'

import {
  formatBucketRange,
  getAvailability,
  getServiceHealth,
  getServiceHealthLabel,
  getStatusSegmentClass,
  isLowCacheRate,
} from '../lib/status'
import type { ServiceStatusBucket } from '../types'

interface StatusStripProps {
  group: string
  buckets: ServiceStatusBucket[]
  stepSeconds: number
  windowEnd: number
}

/**
 * Status history of one group, oldest first. The strip is a single tab stop
 * (the newest period); arrow keys, Home and End move between periods. Every
 * period carries its time span, health, availability and request count as
 * text, so colour is never the only signal.
 */
export function StatusStrip(props: StatusStripProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const segmentRefs = useRef<(HTMLLIElement | null)[]>([])
  const [focusedIndex, setFocusedIndex] = useState<number | null>(null)
  const [pinnedIndex, setPinnedIndex] = useState<number | null>(null)
  const [openIndex, setOpenIndex] = useState<number | null>(null)
  const stripRef = useRef<HTMLOListElement>(null)
  const lastIndex = props.buckets.length - 1
  const activeIndex = Math.min(focusedIndex ?? lastIndex, lastIndex)

  useEffect(() => {
    const dismiss = () => {
      setPinnedIndex(null)
      setOpenIndex(null)
    }
    const outside = (event: PointerEvent) => {
      if (
        event.target instanceof Node &&
        !stripRef.current?.contains(event.target)
      ) {
        dismiss()
      }
    }
    const escape = (event: globalThis.KeyboardEvent) => {
      if (event.key === 'Escape') dismiss()
    }
    document.addEventListener('pointerdown', outside)
    document.addEventListener('keydown', escape)
    window.addEventListener('scroll', dismiss, true)
    return () => {
      document.removeEventListener('pointerdown', outside)
      document.removeEventListener('keydown', escape)
      window.removeEventListener('scroll', dismiss, true)
    }
  }, [])

  const handleKeyDown = (event: KeyboardEvent<HTMLOListElement>) => {
    let next: number
    switch (event.key) {
      case 'ArrowLeft':
        next = Math.max(0, activeIndex - 1)
        break
      case 'ArrowRight':
        next = Math.min(lastIndex, activeIndex + 1)
        break
      case 'Home':
        next = 0
        break
      case 'End':
        next = lastIndex
        break
      default:
        return
    }
    event.preventDefault()
    setFocusedIndex(next)
    segmentRefs.current[next]?.focus()
  }

  return (
    <ol
      ref={stripRef}
      aria-label={t('Status history of {{group}}, oldest first', {
        group: props.group,
      })}
      className='flex h-7 items-stretch gap-[2px]'
      onKeyDown={handleKeyDown}
    >
      {props.buckets.map((bucket, index) => {
        const health = getServiceHealth(bucket)
        const healthLabel =
          health === 'no_data' && bucket.request_count > 0
            ? t('Low sample count')
            : getServiceHealthLabel(health, t)
        const availability = getAvailability(bucket)
        const timeRange = formatBucketRange(
          bucket.start,
          Math.min(bucket.start + props.stepSeconds, props.windowEnd)
        )
        const details =
          availability == null
            ? [t(bucket.aggregated === false ? 'No samples' : 'No requests')]
            : [
                `${t('Availability')} ${formatPercent(availability)}`,
                `${t('Requests')} ${formatNumber(bucket.request_count, locale)}`,
              ]
        if ((bucket.latency_sample_count ?? 0) > 0) {
          details.push(
            t('{{count}} latency samples', {
              count: bucket.latency_sample_count,
            })
          )
        }
        if ((bucket.ttft_sample_count ?? 0) > 0) {
          details.push(
            t('{{count}} first-token samples', {
              count: bucket.ttft_sample_count,
            })
          )
        }
        if (bucket.cache_rate != null) {
          details.push(
            `${t('Cache hit rate')} ${formatPercent(bucket.cache_rate * 100)}`
          )
        }
        if (isLowCacheRate(bucket)) details.push(t('Low cache rate'))
        if ((bucket.cache_excluded_user_count ?? 0) > 0) {
          details.push(t('Outlier cache users filtered'))
        }
        return (
          <Tooltip
            key={bucket.start}
            open={openIndex === index}
            onOpenChange={(open, details) => {
              if (
                !open &&
                (details.reason === 'escape-key' ||
                  details.reason === 'outside-press')
              ) {
                setPinnedIndex(null)
                setOpenIndex(null)
                return
              }
              if (pinnedIndex == null) setOpenIndex(open ? index : null)
            }}
          >
            <TooltipTrigger
              closeOnClick={false}
              render={
                <li
                  ref={(element) => {
                    segmentRefs.current[index] = element
                  }}
                  tabIndex={index === activeIndex ? 0 : -1}
                  aria-label={[timeRange, healthLabel, ...details].join(', ')}
                  onFocus={() => {
                    setFocusedIndex(index)
                    setPinnedIndex(null)
                    setOpenIndex(index)
                  }}
                  onClick={() => {
                    const next = pinnedIndex === index ? null : index
                    setPinnedIndex(next)
                    setOpenIndex(next)
                  }}
                  onKeyDown={(event) => {
                    if (event.key === 'Enter' || event.key === ' ') {
                      event.preventDefault()
                      const next = pinnedIndex === index ? null : index
                      setPinnedIndex(next)
                      setOpenIndex(next)
                    }
                  }}
                  className={cn(
                    'focus-visible:ring-ring min-w-0 flex-1 rounded-[2px] transition-opacity outline-none hover:opacity-75 focus-visible:ring-2',
                    getStatusSegmentClass(bucket)
                  )}
                />
              }
            />
            <TooltipContent
              role='tooltip'
              className='flex-col items-start gap-0.5'
            >
              <span className='font-medium tabular-nums'>{timeRange}</span>
              <span>{healthLabel}</span>
              {details.map((detail) => (
                <span key={detail} className='tabular-nums'>
                  {detail}
                </span>
              ))}
              {bucket.p50_latency_ms != null && (
                <span className='tabular-nums'>
                  {t('P50 latency')} {formatLatency(bucket.p50_latency_ms)}
                </span>
              )}
            </TooltipContent>
          </Tooltip>
        )
      })}
    </ol>
  )
}
