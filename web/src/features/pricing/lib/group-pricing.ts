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
import type { PricingModel } from '../types'
import { getDynamicPricingSummary } from './dynamic-price'
import { getConfiguredGroupRatio } from './model-helpers'

/** Use the selected group's expression, or the lowest available input price. */
export function withGroupPricing(
  model: PricingModel,
  selectedGroup?: string
): PricingModel {
  if (!model.group_billing_expr) return model
  const groups = model.enable_groups ?? []
  let chosen = groups.includes(selectedGroup ?? '') ? selectedGroup : undefined
  if (!chosen) {
    let lowest = Number.POSITIVE_INFINITY
    for (const group of groups) {
      const expression = model.group_billing_expr[group] ?? model.billing_expr
      if (!expression) continue
      const summary = getDynamicPricingSummary(
        { ...model, billing_mode: 'tiered_expr', billing_expr: expression },
        { tokenUnit: 'M' }
      )
      const entry = summary?.entries.find(
        (item) =>
          item.field === 'inputPrice' ||
          item.field === 'fixedPrice' ||
          item.field === 'modelPrice'
      )
      if (!entry) continue
      const price =
        entry.value * getConfiguredGroupRatio(model.group_ratio ?? {}, group)
      if (price < lowest) {
        lowest = price
        chosen = group
      }
    }
  }
  if (!chosen) return model
  const expression = model.group_billing_expr[chosen] ?? model.billing_expr
  if (!expression) return model
  return {
    ...model,
    billing_mode: 'tiered_expr',
    billing_expr: expression,
    pricing_group: chosen,
  }
}
