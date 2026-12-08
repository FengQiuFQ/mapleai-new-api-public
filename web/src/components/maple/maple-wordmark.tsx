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

import { cn } from '@/lib/utils'

import { MAPLE_LEAF_IMAGE } from './maple-leaf'

/** Vocabulary woven into the letterforms — the things a gateway moves. */
const TOKEN_WORDS = [
  'Token',
  'Stream',
  'Memory',
  'Agent',
  'Context',
  'Skill',
  'Tool',
  'Model',
  'Prompt',
  'Reason',
  'Session',
  'MapleAI',
] as const

const ROW_COUNT = 19
const WORDS_PER_ROW = 28

/** Each row starts at a different word so the texture never forms columns. */
const TOKEN_ROWS: readonly string[] = Array.from(
  { length: ROW_COUNT },
  (_, row) =>
    Array.from(
      { length: WORDS_PER_ROW },
      (_, i) => TOKEN_WORDS[(row * 5 + i) % TOKEN_WORDS.length]
    ).join(' · ')
)

const WORDMARK_TEXT = {
  x: 36,
  y: 214,
  textLength: 826,
  fontSize: 214,
} as const

type MapleWordmarkProps = {
  className?: string
  /** Accessible name; defaults to the brand name. */
  label?: string
  /** Soft halo behind the letters. Off by default; the mark is meant to be crisp. */
  glow?: boolean
}

/**
 * MapleAI banner wordmark.
 *
 * The letters are a mask: behind them sits the amber → vermilion brand ramp
 * and a quiet monospace texture of gateway vocabulary. Rendered as inline SVG
 * so it stays sharp at any size and follows the palette tokens in maple.css.
 */
export function MapleWordmark(props: MapleWordmarkProps) {
  const uid = useId().replaceAll(':', '')
  const rampId = `maple-ramp-${uid}`
  const maskId = `maple-mask-${uid}`
  const glowId = `maple-glow-${uid}`
  const sweepId = `maple-sweep-${uid}`

  return (
    <svg
      viewBox='0 0 1040 300'
      role='img'
      aria-label={props.label ?? 'MapleAI'}
      className={cn('h-auto w-full select-none', props.className)}
    >
      <defs>
        <linearGradient id={rampId} x1='0' y1='0' x2='1' y2='0'>
          <stop offset='0' style={{ stopColor: 'var(--maple-amber)' }} />
          <stop offset='0.55' style={{ stopColor: 'var(--maple-orange)' }} />
          <stop offset='1' style={{ stopColor: 'var(--maple-red)' }} />
        </linearGradient>
        <mask
          id={maskId}
          maskUnits='userSpaceOnUse'
          x='0'
          y='0'
          width='1040'
          height='300'
        >
          <text
            x={WORDMARK_TEXT.x}
            y={WORDMARK_TEXT.y}
            textLength={WORDMARK_TEXT.textLength}
            lengthAdjust='spacingAndGlyphs'
            fontSize={WORDMARK_TEXT.fontSize}
            fontWeight='800'
            fill='#fff'
            style={{ fontFamily: 'var(--font-ui-sans)' }}
          >
            MapleAI
          </text>
        </mask>
        <filter id={glowId} x='-10%' y='-40%' width='120%' height='180%'>
          <feGaussianBlur stdDeviation='20' />
        </filter>
        {/* Leading edge of the one-shot reveal; crosses the mask once on mount. */}
        <linearGradient id={sweepId} x1='0' y1='0' x2='1' y2='0'>
          <stop offset='0' stopColor='#fff' stopOpacity='0' />
          <stop offset='0.55' stopColor='#fff' stopOpacity='0.45' />
          <stop offset='1' stopColor='#fff' stopOpacity='0' />
        </linearGradient>
      </defs>

      {props.glow === true && (
        <text
          aria-hidden='true'
          x={WORDMARK_TEXT.x}
          y={WORDMARK_TEXT.y}
          textLength={WORDMARK_TEXT.textLength}
          lengthAdjust='spacingAndGlyphs'
          fontSize={WORDMARK_TEXT.fontSize}
          fontWeight='800'
          fill={`url(#${rampId})`}
          filter={`url(#${glowId})`}
          opacity='0.22'
          style={{ fontFamily: 'var(--font-ui-sans)' }}
        >
          MapleAI
        </text>
      )}

      <g mask={`url(#${maskId})`} aria-hidden='true'>
        <rect width='1040' height='300' fill={`url(#${rampId})`} />
        <g
          fill='#000'
          fillOpacity='0.17'
          fontSize='11'
          fontWeight='600'
          style={{
            fontFamily:
              'ui-monospace, SFMono-Regular, Menlo, Consolas, monospace',
          }}
        >
          {TOKEN_ROWS.map((row, index) => (
            <text
              // Rows repeat by design, so the position is the identity.
              // eslint-disable-next-line react/no-array-index-key
              key={index}
              x={-((index * 37) % 90)}
              y={52 + index * 11.6}
            >
              {row}
            </text>
          ))}
        </g>
        <rect
          aria-hidden='true'
          className='maple-wordmark-sweep'
          x='-260'
          y='0'
          width='260'
          height='300'
          fill={`url(#${sweepId})`}
        />
      </g>

      <image
        aria-hidden='true'
        href={MAPLE_LEAF_IMAGE}
        x='872'
        y='22'
        width='120'
        height='120'
        transform='rotate(14 932 82)'
      />
    </svg>
  )
}
