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
import i18next from 'i18next'
import { describe, expect, it } from 'vitest'

import { REDEMPTION_INVOICE_SOURCE_TYPES } from '../../types'
import {
  getRedemptionFormSchema,
  REDEMPTION_FORM_DEFAULT_VALUES,
  transformFormDataToPayload,
  transformRedemptionToFormDefaults,
} from '../redemption-form'

const schema = getRedemptionFormSchema(i18next.t)
const base = { ...REDEMPTION_FORM_DEFAULT_VALUES, name: 'fixture' }

describe('redemption invoice funding facts', () => {
  it.each([
    ['', ''],
    ['0.01', '0.01'],
    ['1', '1.00'],
    ['12.3', '12.30'],
    ['1234.56', '1234.56'],
    ['999999999.99', '999999999.99'],
    ['1000000000', '1000000000.00'],
    ['1000000000.00', '1000000000.00'],
  ])('preserves the exact CNY decimal %s as %s', (raw, canonical) => {
    const values = schema.parse({ ...base, invoice_amount_cny: raw })
    expect(transformFormDataToPayload(values).invoice_amount_cny).toBe(
      canonical
    )
  })

  it.each([
    '0',
    '0.00',
    '0.001',
    '1.234',
    '1000000000.01',
    '1000000001',
    '1e2',
    '01',
    '+1',
    '-1',
    '1.',
    ' 1',
    '1 ',
    'NaN',
    'Infinity',
    '1,00',
  ])('rejects a noncanonical or out-of-range amount %s', (raw) => {
    expect(schema.safeParse({ ...base, invoice_amount_cny: raw }).success).toBe(
      false
    )
  })

  it.each(REDEMPTION_INVOICE_SOURCE_TYPES)(
    'accepts the known %s source without a cash amount',
    (source) => {
      const values = schema.parse({
        ...base,
        invoice_source_type: source,
        invoice_source_ref: 'accounting-fixture',
      })
      expect(transformFormDataToPayload(values)).toMatchObject({
        invoice_source_type: source,
        invoice_source_ref: 'accounting-fixture',
        invoice_amount_cny: '',
      })
    }
  )

  it('limits a provided invoice amount to a paid balance code', () => {
    expect(
      schema.safeParse({
        ...base,
        invoice_source_type: 'admin_balance',
        invoice_amount_cny: '1',
      }).success
    ).toBe(false)
    expect(
      schema.safeParse({ ...base, invoice_source_type: 'unrecognized' }).success
    ).toBe(false)
  })

  it.each([
    ['a'.repeat(255), true],
    ['a'.repeat(256), false],
    ['汉'.repeat(85), true],
    ['汉'.repeat(86), false],
    ['line\rbreak', false],
    ['line\nbreak', false],
    ['null\0character', false],
    ['reference\tpart', true],
  ])(
    'matches the reference byte and character boundary',
    (reference, valid) => {
      expect(
        schema.safeParse({ ...base, invoice_source_ref: reference }).success
      ).toBe(valid)
    }
  )

  it('omits all immutable provenance from an update even when values are present', () => {
    const payload = transformFormDataToPayload(
      {
        ...base,
        invoice_source_ref: 'private-accounting',
        invoice_amount_cny: '12.34',
      },
      'update'
    )
    expect(payload).not.toHaveProperty('invoice_source_type')
    expect(payload).not.toHaveProperty('invoice_source_ref')
    expect(payload).not.toHaveProperty('invoice_amount_cny')
    expect(payload).toMatchObject({ name: 'fixture', count: 1 })
  })

  it('does not place persisted provenance into editable historical form values', () => {
    const values = transformRedemptionToFormDefaults({
      id: 1,
      user_id: 1,
      name: 'historical',
      key: '',
      status: 3,
      quota: 500000,
      created_time: 1,
      redeemed_time: 2,
      expired_time: 0,
      used_user_id: 2,
      invoice_source_type: 'payment_balance',
      invoice_source_ref: 'historical-payment',
      invoice_amount_cny: '99.99',
    })
    expect(values).toMatchObject({
      invoice_source_type: 'balance',
      invoice_source_ref: '',
      invoice_amount_cny: '',
    })
    expect(transformFormDataToPayload(values, 'update')).not.toHaveProperty(
      'invoice_source_type'
    )
  })
})
