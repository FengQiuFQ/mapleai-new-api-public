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
import { useId } from 'react'

import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { cn } from '@/lib/utils'

import {
  buildTrendPath,
  niceTrendMax,
  toTrendCoordinates,
} from '../../lib/usage'

export type TrendSeries = {
  id: string
  /** Already translated */
  label: string
  values: number[]
  /** Secondary series are drawn lighter and without the area fill */
  emphasis: 'primary' | 'secondary' | 'dashed'
}

type TokenTrendChartProps = {
  series: TrendSeries[]
  /** One label per value, already formatted */
  labels: string[]
  formatValue: (value: number) => string
  'aria-label': string
}

const GRID_STEPS = [1, 0.75, 0.5, 0.25, 0] as const
const MAX_AXIS_LABELS = 6
/** Past this many buckets the dots crowd the line, so only the line shows. */
const MAX_DOTTED_POINTS = 48

const SERIES_STROKE: Record<TrendSeries['emphasis'], string> = {
  primary: 'text-primary',
  secondary: 'text-primary/45',
  dashed: 'text-primary/45',
}

/**
 * Single-hue trend chart. The plot is an SVG stretched to the container;
 * axis labels, dots and hover columns are HTML so they keep their shape.
 */
export function TokenTrendChart(props: TokenTrendChartProps) {
  const pointCount = props.labels.length
  const max = niceTrendMax(
    Math.max(0, ...props.series.flatMap((item) => item.values))
  )
  const plotted = props.series.map((item) => ({
    ...item,
    coordinates: toTrendCoordinates(item.values, max),
  }))
  const primary = plotted.find((item) => item.emphasis === 'primary')
  const labelEvery = Math.max(1, Math.ceil(pointCount / MAX_AXIS_LABELS))
  const showDots = pointCount <= MAX_DOTTED_POINTS
  const fillId = `trend-fill-${useId().replaceAll(/[^\w-]/g, '')}`

  return (
    <div role='img' aria-label={props['aria-label']} className='flex gap-3'>
      <div
        aria-hidden='true'
        className='text-muted-foreground flex h-60 shrink-0 flex-col justify-between text-end text-[11px] leading-none tabular-nums'
      >
        {GRID_STEPS.map((step) => (
          <span key={step}>{props.formatValue(max * step)}</span>
        ))}
      </div>

      <div className='min-w-0 flex-1'>
        <div className='relative h-60'>
          <svg
            viewBox='0 0 100 100'
            preserveAspectRatio='none'
            aria-hidden='true'
            className='text-primary absolute inset-0 size-full overflow-visible'
          >
            <defs>
              <linearGradient id={fillId} x1='0' x2='0' y1='0' y2='1'>
                <stop offset='0%' stopColor='currentColor' stopOpacity='0.28' />
                <stop offset='100%' stopColor='currentColor' stopOpacity='0' />
              </linearGradient>
            </defs>
            {GRID_STEPS.map((step) => (
              <line
                key={step}
                x1='0'
                x2='100'
                y1={100 - step * 100}
                y2={100 - step * 100}
                className='stroke-border'
                strokeWidth='1'
                vectorEffect='non-scaling-stroke'
              />
            ))}
            {primary && primary.coordinates.length > 1 && (
              <path
                d={`${buildTrendPath(primary.coordinates)}L100 100L0 100Z`}
                fill={`url(#${fillId})`}
              />
            )}
            {plotted.map((item) => (
              <path
                key={item.id}
                d={buildTrendPath(item.coordinates)}
                className={SERIES_STROKE[item.emphasis]}
                fill='none'
                stroke='currentColor'
                strokeWidth={item.emphasis === 'primary' ? 2 : 1.5}
                strokeDasharray={item.emphasis === 'dashed' ? '4 4' : undefined}
                strokeLinecap='round'
                strokeLinejoin='round'
                vectorEffect='non-scaling-stroke'
              />
            ))}
          </svg>

          {showDots &&
            primary?.coordinates.map((point, index) => (
              <span
                // eslint-disable-next-line react/no-array-index-key -- one dot per fixed time bucket
                key={index}
                aria-hidden='true'
                className='bg-background border-primary pointer-events-none absolute size-1.5 -translate-x-1/2 -translate-y-1/2 rounded-full border'
                style={{ left: `${point.x}%`, top: `${point.y}%` }}
              />
            ))}

          <div className='absolute inset-0 flex'>
            {props.labels.map((label, index) => (
              <Tooltip
                // eslint-disable-next-line react/no-array-index-key -- one column per fixed time bucket
                key={index}
              >
                <TooltipTrigger
                  render={
                    <span
                      className={cn(
                        'hover:bg-primary/5 h-full flex-1 rounded-sm transition-colors',
                        pointCount > 1 && 'first:flex-[0.5] last:flex-[0.5]'
                      )}
                    />
                  }
                />
                <TooltipContent>
                  <span className='block font-medium'>{label}</span>
                  {props.series.map((item) => (
                    <span key={item.id} className='block tabular-nums'>
                      {item.label}: {props.formatValue(item.values[index] ?? 0)}
                    </span>
                  ))}
                </TooltipContent>
              </Tooltip>
            ))}
          </div>
        </div>

        <div
          aria-hidden='true'
          className='text-muted-foreground relative mt-2 h-4 text-[11px] leading-none tabular-nums'
        >
          {props.labels.map((label, index) => {
            if (index % labelEvery !== 0) return null
            const position =
              pointCount === 1 ? 50 : (index / (pointCount - 1)) * 100
            return (
              <span
                // eslint-disable-next-line react/no-array-index-key -- one label per fixed time bucket
                key={index}
                className={cn(
                  'absolute whitespace-nowrap',
                  index === 0 ? 'translate-x-0' : '-translate-x-1/2'
                )}
                style={{ left: `${position}%` }}
              >
                {label}
              </span>
            )
          })}
        </div>
      </div>
    </div>
  )
}
