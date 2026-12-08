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
import { describe, expect, it } from 'vitest'

import { withGroupPricing } from '../lib/group-pricing'
import { getDisplayGroupRatio } from '../lib/model-helpers'
import type { PricingModel } from '../types'

const model: PricingModel = {
  id: 1,
  model_name: 'shared-model',
  quota_type: 0,
  model_ratio: 1,
  completion_ratio: 1,
  billing_mode: 'tiered_expr',
  billing_expr: 'tier("base", p * 8)',
  enable_groups: ['a', 'b'],
  group_ratio: { a: 0.1, b: 0.2 },
  group_billing_expr: {
    a: 'tier("a", p * 8)',
    b: 'tier("b", p * 2)',
  },
}

describe('group pricing', () => {
  it('selects the expression of the requested group without renaming the model', () => {
    const actual = withGroupPricing(model, 'a')
    expect(actual.model_name).toBe('shared-model')
    expect(actual.billing_expr).toBe(model.group_billing_expr?.a)
    expect(getDisplayGroupRatio(actual, 'a')).toBe(0.1)
    expect(actual.enable_groups).toEqual(['a', 'b'])
  })

  it('compares effective prices instead of selecting the smallest ratio', () => {
    const actual = withGroupPricing(model)
    expect(actual.billing_expr).toBe(model.group_billing_expr?.b)
    expect(getDisplayGroupRatio(actual)).toBe(0.2)
  })

  it('preserves explicit free pricing and leaves the shared model intact', () => {
    const actual = withGroupPricing({ ...model, group_ratio: { a: 0, b: 0.2 } })
    expect(actual.pricing_group).toBe('a')
    expect(getDisplayGroupRatio(actual)).toBe(0)
    expect(model.billing_expr).toBe('tier("base", p * 8)')
  })

  it('uses the model expression when the selected group has no override', () => {
    const actual = withGroupPricing(
      { ...model, group_billing_expr: { b: 'tier("b", p * 2)' } },
      'a'
    )
    expect(actual.billing_expr).toBe(model.billing_expr)
  })
})
