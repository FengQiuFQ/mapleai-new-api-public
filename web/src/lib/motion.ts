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
import type { Transition, Variants } from 'motion/react'

export const MOTION_EASE = {
  out: [0.23, 1, 0.32, 1],
  inOut: [0.77, 0, 0.175, 1],
  drawer: [0.32, 0.72, 0, 1],
  press: [0.3, 0, 0.2, 1],
} as const

/** Seconds, matching the CSS motion tokens. */
export const MOTION_DURATION = {
  instant: 0,
  fast: 0.14,
  normal: 0.22,
  slow: 0.24,
  pageOpacity: 0.095,
  pageTransform: 0.105,
  dialogEnterOpacity: 0.22,
  dialogEnterTransform: 0.24,
  dialogExitOpacity: 0.15,
  dialogExitTransform: 0.16,
  reducedOpacity: 0,
} as const

export const MOTION_TRANSITION: Record<string, Transition> = {
  default: { duration: MOTION_DURATION.normal, ease: MOTION_EASE.out },
  fast: { duration: MOTION_DURATION.fast, ease: MOTION_EASE.out },
  slow: { duration: MOTION_DURATION.slow, ease: MOTION_EASE.out },
  spring: { type: 'spring', damping: 20, stiffness: 300 },
  snappy: { duration: MOTION_DURATION.pageTransform, ease: MOTION_EASE.out },
  page: {
    duration: MOTION_DURATION.pageTransform,
    ease: MOTION_EASE.out,
    opacity: { duration: MOTION_DURATION.pageOpacity, ease: MOTION_EASE.out },
  },
  dialogEnter: {
    duration: MOTION_DURATION.dialogEnterTransform,
    ease: MOTION_EASE.out,
    opacity: {
      duration: MOTION_DURATION.dialogEnterOpacity,
      ease: MOTION_EASE.out,
    },
  },
  dialogExit: {
    duration: MOTION_DURATION.dialogExitTransform,
    ease: MOTION_EASE.out,
    opacity: {
      duration: MOTION_DURATION.dialogExitOpacity,
      ease: MOTION_EASE.out,
    },
  },
  none: { duration: MOTION_DURATION.instant },
}

export const MOTION_VARIANTS = {
  pageEnter: {
    initial: { opacity: 0, y: 3 },
    animate: {
      opacity: 1,
      y: 0,
      transition: MOTION_TRANSITION.page,
    },
    exit: { opacity: 0 },
  },
  fadeIn: {
    initial: { opacity: 0 },
    animate: { opacity: 1 },
    exit: { opacity: 0 },
  },
  scaleIn: {
    initial: { opacity: 0, scale: 0.96 },
    animate: { opacity: 1, scale: 1 },
    exit: { opacity: 0, scale: 0.96 },
  },
  slideUp: {
    initial: { opacity: 0, y: 16 },
    animate: { opacity: 1, y: 0 },
    exit: { opacity: 0, y: 16 },
  },
  slideDown: {
    initial: { opacity: 0, y: -16 },
    animate: { opacity: 1, y: 0 },
    exit: { opacity: 0, y: -16 },
  },
  tableRow: {
    initial: { opacity: 0, y: 4 },
    animate: { opacity: 1, y: 0 },
  },
  cardItem: {
    initial: { opacity: 0, y: 12, scale: 0.98 },
    animate: { opacity: 1, y: 0, scale: 1 },
  },
  sidebarSlide: {
    initial: { opacity: 0, x: -8 },
    animate: { opacity: 1, x: 0 },
    exit: { opacity: 0, x: -8 },
  },
} as const

export const STAGGER_VARIANTS: Variants = {
  initial: {},
  animate: { transition: { staggerChildren: 0.04 } },
}

export const STAGGER_ITEM_VARIANTS: Variants = {
  initial: { opacity: 0, y: 8 },
  animate: { opacity: 1, y: 0, transition: MOTION_TRANSITION.default },
}

export const TABLE_STAGGER_VARIANTS: Variants = {
  initial: {},
  animate: { transition: { staggerChildren: 0.03 } },
}

export const TABLE_ROW_VARIANTS: Variants = {
  initial: { opacity: 0, y: 4 },
  animate: { opacity: 1, y: 0, transition: MOTION_TRANSITION.fast },
}

export const CARD_STAGGER_VARIANTS: Variants = {
  initial: {},
  animate: { transition: { staggerChildren: 0.05 } },
}

export const CARD_ITEM_VARIANTS: Variants = {
  initial: { opacity: 0, y: 12, scale: 0.98 },
  animate: {
    opacity: 1,
    y: 0,
    scale: 1,
    transition: MOTION_TRANSITION.default,
  },
}

export const SIDEBAR_STAGGER_VARIANTS: Variants = {
  initial: {},
  animate: { transition: { staggerChildren: 0.03, delayChildren: 0.05 } },
}

export const SIDEBAR_ITEM_VARIANTS: Variants = {
  initial: { opacity: 0, x: -8 },
  animate: { opacity: 1, x: 0, transition: MOTION_TRANSITION.fast },
}
