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
import type { CSSProperties } from 'react'

import { cn } from '@/lib/utils'

import {
  MAPLE_LEAF_PATH,
  MAPLE_LEAF_STROKE,
  MAPLE_LEAF_VIEWBOX,
} from './maple-leaf'

type LeafSpec = {
  /** Horizontal start, as a percentage of the layer width. */
  left: string
  /** Rendered size in pixels. */
  size: number
  /** Seconds for one fall. */
  duration: number
  /** Negative delays start a leaf mid-flight so the layer is never empty. */
  delay: number
  /** Sideways travel over one fall. */
  drift: string
  /** Peak opacity — kept low so text always wins. */
  opacity: number
  /** Seconds for one sway cycle. */
  sway: number
}

/**
 * A fixed, hand-tuned set (no randomness): few, small, slow and faint, with
 * unequal periods so the pattern does not visibly repeat.
 */
const LEAVES: readonly LeafSpec[] = [
  {
    left: '7%',
    size: 15,
    duration: 27,
    delay: -5,
    drift: '7vw',
    opacity: 0.26,
    sway: 7.5,
  },
  {
    left: '21%',
    size: 11,
    duration: 33,
    delay: -19,
    drift: '-4vw',
    opacity: 0.18,
    sway: 9,
  },
  {
    left: '39%',
    size: 17,
    duration: 25,
    delay: -11,
    drift: '5vw',
    opacity: 0.22,
    sway: 6.5,
  },
  {
    left: '61%',
    size: 12,
    duration: 35,
    delay: -27,
    drift: '-6vw',
    opacity: 0.17,
    sway: 8.5,
  },
  {
    left: '77%',
    size: 16,
    duration: 28,
    delay: -14,
    drift: '4vw',
    opacity: 0.24,
    sway: 7,
  },
  {
    left: '91%',
    size: 13,
    duration: 31,
    delay: -22,
    drift: '-5vw',
    opacity: 0.2,
    sway: 10,
  },
]

type MapleLeavesProps = {
  className?: string
  /** How many leaves to show (1–6). Defaults to all six. */
  count?: number
}

/**
 * Decorative falling maple leaves for public pages.
 *
 * Sits behind the content of a `position: relative` parent, ignores pointer
 * events, is hidden from assistive technology, and is removed entirely when
 * the visitor prefers reduced motion (see maple.css).
 */
export function MapleLeaves(props: MapleLeavesProps) {
  const count = Math.min(
    Math.max(props.count ?? LEAVES.length, 1),
    LEAVES.length
  )

  return (
    <div
      aria-hidden='true'
      data-slot='maple-leaves'
      className={cn('maple-leaf-layer', props.className)}
    >
      {LEAVES.slice(0, count).map((leaf) => (
        <span
          key={leaf.left}
          className='maple-leaf'
          style={
            {
              left: leaf.left,
              '--maple-leaf-duration': `${leaf.duration}s`,
              '--maple-leaf-delay': `${leaf.delay}s`,
              '--maple-leaf-drift': leaf.drift,
              '--maple-leaf-opacity': leaf.opacity,
              '--maple-leaf-sway': `${leaf.sway}s`,
            } as CSSProperties
          }
        >
          <span>
            <svg
              viewBox={MAPLE_LEAF_VIEWBOX}
              width={leaf.size}
              height={leaf.size}
              className='text-[var(--maple-orange)]'
            >
              <path
                d={MAPLE_LEAF_PATH}
                fill='currentColor'
                stroke='currentColor'
                strokeWidth={MAPLE_LEAF_STROKE}
                strokeLinejoin='round'
              />
            </svg>
          </span>
        </span>
      ))}
    </div>
  )
}
