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

import type {
  ModelOrder,
  PricingModel,
  PricingVendor,
} from '@/features/pricing/types'

import {
  orderShowcaseModels,
  orderShowcaseVendors,
} from '../lib/showcase-models'

function model(name: string, vendor?: string): PricingModel {
  return {
    id: 1,
    model_name: name,
    vendor_name: vendor,
    quota_type: 0,
    model_ratio: 1,
    completion_ratio: 1,
    enable_groups: ['default'],
  }
}

function vendor(id: number, name: string): PricingVendor {
  return { id, name }
}

const catalogue = [
  model('alpha', 'Acme'),
  model('beta', 'Birch'),
  model('gamma', 'Cedar'),
]

const names = (models: readonly PricingModel[]) =>
  models.map((item) => item.model_name)

describe('orderShowcaseModels', () => {
  it('follows the operator recommendation when one is set', () => {
    const order: ModelOrder = {
      recommended: ['gamma', 'alpha'],
      requests: ['beta', 'gamma', 'alpha'],
      tokens: [],
    }

    const result = orderShowcaseModels(catalogue, order)

    expect(result.orderedBy).toBe('recommended')
    expect(names(result.models).slice(0, 2)).toEqual(['gamma', 'alpha'])
  })

  it('falls back to request counts when nothing is recommended', () => {
    const order: ModelOrder = {
      recommended: [],
      requests: ['beta', 'gamma', 'alpha'],
      tokens: [],
    }

    const result = orderShowcaseModels(catalogue, order)

    expect(result.orderedBy).toBe('requests')
    expect(names(result.models)).toEqual(['beta', 'gamma', 'alpha'])
  })

  it('keeps the catalogue order and leaves the input untouched without usage data', () => {
    const input = [...catalogue]

    const result = orderShowcaseModels(input)

    expect(result.orderedBy).toBeNull()
    expect(names(result.models)).toEqual(['alpha', 'beta', 'gamma'])
    expect(result.models).not.toBe(input)
  })
})

describe('orderShowcaseVendors', () => {
  it('puts the vendor of the first model first and drops vendors without models', () => {
    const vendors = [
      vendor(1, 'Acme'),
      vendor(2, 'Birch'),
      vendor(3, 'Cedar'),
      vendor(4, 'Dormant'),
    ]
    const models = [
      model('cedar-1', 'Cedar'),
      model('acme-1', 'Acme'),
      model('cedar-2', 'Cedar'),
      model('loose'),
      model('birch-1', 'Birch'),
    ]

    const result = orderShowcaseVendors(vendors, models)

    expect(result.map((item) => item.name)).toEqual(['Cedar', 'Acme', 'Birch'])
  })

  it('returns no vendors for an empty catalogue', () => {
    expect(orderShowcaseVendors([vendor(1, 'Acme')], [])).toEqual([])
  })
})
