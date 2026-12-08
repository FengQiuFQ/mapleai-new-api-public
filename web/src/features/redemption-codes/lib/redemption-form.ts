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
import type { TFunction } from 'i18next'
import { z } from 'zod'

import { parseQuotaFromDollars, quotaUnitsToEditableAmount } from '@/lib/format'

import {
  REDEMPTION_VALIDATION,
  getRedemptionFormErrorMessages,
} from '../constants'
import {
  REDEMPTION_INVOICE_SOURCE_TYPES,
  type RedemptionFormData,
  type Redemption,
  type RedemptionInvoiceSourceType,
} from '../types'

// ============================================================================
// Form Schema (use getRedemptionFormSchema(t) in components for i18n messages)
// ============================================================================

export function getRedemptionFormSchema(t: TFunction) {
  const msg = getRedemptionFormErrorMessages(t)
  return z
    .object({
      name: z
        .string()
        .min(REDEMPTION_VALIDATION.NAME_MIN_LENGTH, msg.NAME_LENGTH_INVALID)
        .max(REDEMPTION_VALIDATION.NAME_MAX_LENGTH, msg.NAME_LENGTH_INVALID),
      quota_dollars: z.number().min(0, t('Quota must be a positive number')),
      expired_time: z.date().nullable(),
      count: z
        .number()
        .min(REDEMPTION_VALIDATION.COUNT_MIN, msg.COUNT_INVALID)
        .max(REDEMPTION_VALIDATION.COUNT_MAX, msg.COUNT_INVALID)
        .optional(),
      invoice_source_type: z.enum(REDEMPTION_INVOICE_SOURCE_TYPES, {
        error: t('Select a valid funding source'),
      }),
      invoice_source_ref: z
        .string()
        .refine(
          (value) =>
            new TextEncoder().encode(value).length <= 255 &&
            !['\r', '\n', '\0'].some((character) => value.includes(character)),
          t(
            'Funding reference must be at most 255 UTF-8 bytes without line breaks or NUL'
          )
        ),
      invoice_amount_cny: z
        .string()
        .refine(
          (value) => canonicalInvoiceAmount(value) !== null,
          t(
            'Enter a positive CNY amount up to 1000000000 with at most two decimal places'
          )
        ),
    })
    .superRefine((data, context) => {
      if (
        data.invoice_source_type !== 'balance' &&
        data.invoice_amount_cny !== ''
      ) {
        context.addIssue({
          code: 'custom',
          path: ['invoice_amount_cny'],
          message: t('Only paid balance codes may specify an invoice amount'),
        })
      }
    })
}

function canonicalInvoiceAmount(value: string): string | null {
  if (value === '') return ''
  const match = /^(0|[1-9]\d{0,9})(?:\.(\d{1,2}))?$/.exec(value)
  const whole = match?.[1]
  if (!whole) return null
  const fraction = (match?.[2] ?? '').padEnd(2, '0')
  if (
    (whole === '0' && fraction === '00') ||
    (whole.length === 10 && (whole !== '1000000000' || fraction !== '00'))
  ) {
    return null
  }
  return `${whole}.${fraction}`
}

export type RedemptionFormValues = {
  name: string
  quota_dollars: number
  expired_time: Date | null
  count?: number
  invoice_source_type: RedemptionInvoiceSourceType
  invoice_source_ref: string
  invoice_amount_cny: string
}

// ============================================================================
// Form Defaults
// ============================================================================

export const REDEMPTION_FORM_DEFAULT_VALUES: RedemptionFormValues = {
  name: '',
  quota_dollars: 10,
  expired_time: null,
  count: 1,
  invoice_source_type: 'balance',
  invoice_source_ref: '',
  invoice_amount_cny: '',
}

// ============================================================================
// Form Data Transformation
// ============================================================================

/**
 * Transform form data to API payload
 */
export function transformFormDataToPayload(
  data: RedemptionFormValues,
  mode: 'create' | 'update' = 'create'
): RedemptionFormData {
  const payload: RedemptionFormData = {
    name: data.name,
    quota: parseQuotaFromDollars(data.quota_dollars),
    expired_time: data.expired_time
      ? Math.floor(data.expired_time.getTime() / 1000)
      : 0,
    count: data.count || 1,
  }
  if (mode === 'create') {
    const amount = canonicalInvoiceAmount(data.invoice_amount_cny)
    if (amount === null) throw new Error('Invalid redemption invoice amount')
    payload.invoice_source_type = data.invoice_source_type
    payload.invoice_source_ref = data.invoice_source_ref
    payload.invoice_amount_cny =
      data.invoice_source_type === 'balance' ? amount : ''
  }
  return payload
}

/**
 * Transform redemption data to form defaults
 */
export function transformRedemptionToFormDefaults(
  redemption: Redemption
): RedemptionFormValues {
  return {
    name: redemption.name,
    quota_dollars: quotaUnitsToEditableAmount(redemption.quota),
    expired_time:
      redemption.expired_time > 0
        ? new Date(redemption.expired_time * 1000)
        : null,
    count: 1,
    invoice_source_type: 'balance',
    invoice_source_ref: '',
    invoice_amount_cny: '',
  }
}
