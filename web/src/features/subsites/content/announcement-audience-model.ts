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
import { parseQuotaFromDollars } from '@/lib/format'

import type { AnnouncementTargeting } from './types'

export type ConditionDraft = {
  type: 'balance' | 'subscription'
  operator: string
  value: string
  groups: string[]
}
export type AudienceDraft = ConditionDraft[][]
export const balanceOperators = ['gt', 'gte', 'lt', 'lte', 'eq'] as const

export function serializeAnnouncementAudience(
  draft: AudienceDraft,
  allowed: string[]
): AnnouncementTargeting {
  if (draft.length > 50) throw new Error('Invalid announcement audience')
  return {
    any_of: draft.map((conditions) => {
      if (!conditions.length || conditions.length > 50) {
        throw new Error('Invalid announcement audience')
      }
      return {
        all_of: conditions.map((condition) => {
          if (condition.type === 'subscription') {
            if (
              condition.operator !== 'in' ||
              !condition.groups.length ||
              condition.groups.some((route) => !allowed.includes(route))
            ) {
              throw new Error('Select an available subscription group.')
            }
            return {
              type: 'subscription' as const,
              operator: 'in' as const,
              groups: [...new Set(condition.groups)],
            }
          }
          const amount = Number(condition.value)
          const value = parseQuotaFromDollars(amount)
          if (
            !condition.value.trim() ||
            !Number.isFinite(amount) ||
            !Number.isSafeInteger(value) ||
            !balanceOperators.includes(
              condition.operator as (typeof balanceOperators)[number]
            )
          ) {
            throw new Error('Enter a valid balance threshold.')
          }
          return {
            type: 'balance' as const,
            operator: condition.operator as (typeof balanceOperators)[number],
            value,
          }
        }),
      }
    }),
  }
}
