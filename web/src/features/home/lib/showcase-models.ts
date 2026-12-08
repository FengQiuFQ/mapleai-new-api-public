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
import { SORT_OPTIONS } from '@/features/pricing/constants'
import { sortModels } from '@/features/pricing/lib/filters'
import type {
  ModelOrder,
  PricingModel,
  PricingVendor,
} from '@/features/pricing/types'

type ShowcaseOrder =
  | typeof SORT_OPTIONS.RECOMMENDED
  | typeof SORT_OPTIONS.MOST_REQUESTS
  | null

type ShowcaseModels = {
  models: PricingModel[]
  /** Which order was applied; `null` keeps the catalogue's own order. */
  orderedBy: ShowcaseOrder
}

/**
 * The catalogue in the order the landing page shows it: the operator's
 * recommendation when there is one, else the most requested models first,
 * else the order the catalogue arrived in.
 */
export function orderShowcaseModels(
  models: readonly PricingModel[],
  modelOrder?: ModelOrder
): ShowcaseModels {
  for (const sort of [
    SORT_OPTIONS.RECOMMENDED,
    SORT_OPTIONS.MOST_REQUESTS,
  ] as const) {
    if (modelOrder?.[sort]?.length) {
      return {
        models: sortModels([...models], sort, modelOrder),
        orderedBy: sort,
      }
    }
  }
  return { models: [...models], orderedBy: null }
}

/**
 * The vendors that have at least one of the given models, in the order their
 * first model appears: with models ordered by demand, the busiest vendor comes
 * first. Vendors without models are left out.
 */
export function orderShowcaseVendors(
  vendors: readonly PricingVendor[],
  models: readonly PricingModel[]
): PricingVendor[] {
  const rank = new Map<string, number>()
  for (const model of models) {
    if (model.vendor_name && !rank.has(model.vendor_name)) {
      rank.set(model.vendor_name, rank.size)
    }
  }
  return vendors
    .filter((vendor) => rank.has(vendor.name))
    .sort((a, b) => (rank.get(a.name) ?? 0) - (rank.get(b.name) ?? 0))
}
