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
import type { PaginationState } from '@tanstack/react-table'
import { useMemo, useState, type CSSProperties, type ReactNode } from 'react'

import '@/styles/pricing-paid.css'

import {
  DataTablePagination,
  DataTableView,
  useDataTable,
} from '@/components/data-table'

import { DEFAULT_PRICING_PAGE_SIZE, DEFAULT_TOKEN_UNIT } from '../constants'
import { getPaidPriceAccent } from '../lib/vendor-color'
import type { PricingModel, TokenUnit } from '../types'
import { getPricingColumnClassName, usePricingColumns } from './pricing-columns'
import { PricingTableRow } from './pricing-table-row'

export interface PricingTableProps {
  models: PricingModel[]
  isLoading?: boolean
  priceRate?: number
  usdExchangeRate?: number
  tokenUnit?: TokenUnit
  showRechargePrice?: boolean
  selectedGroup?: string
  selectedVendor?: string
  emptyContent: ReactNode
  onModelClick: (modelName: string) => void
}

export function PricingTable(props: PricingTableProps) {
  const [pagination, setPagination] = useState<PaginationState>({
    pageIndex: 0,
    pageSize: DEFAULT_PRICING_PAGE_SIZE,
  })

  const tokenUnit = props.tokenUnit ?? DEFAULT_TOKEN_UNIT
  const priceRate = props.priceRate ?? 1
  const usdExchangeRate = props.usdExchangeRate ?? 1
  const showRechargePrice = props.showRechargePrice ?? false
  const selectedGroup = props.selectedGroup
  const options = useMemo(
    () => ({
      tokenUnit,
      priceRate,
      usdExchangeRate,
      showRechargePrice,
      selectedGroup,
    }),
    [tokenUnit, priceRate, usdExchangeRate, showRechargePrice, selectedGroup]
  )

  const columns = usePricingColumns(options)

  const { table } = useDataTable({
    data: props.models,
    columns,
    pageCount: Math.ceil(props.models.length / pagination.pageSize),
    pagination,
    onPaginationChange: setPagination,
    manualPagination: false,
    enableSorting: false,
    withFilteredRowModel: false,
    withSortedRowModel: false,
    withFacetedRowModel: false,
  })

  return (
    <div
      className='pricing-table min-w-0 space-y-4'
      style={
        {
          '--pricing-paid-accent': getPaidPriceAccent(props.selectedVendor),
        } as CSSProperties
      }
    >
      <DataTableView
        table={table}
        isLoading={props.isLoading}
        emptyContent={props.emptyContent}
        skeletonKeyPrefix='pricing-skeleton'
        applyHeaderSize
        splitHeader
        containerClassName='min-w-0 rounded-xl'
        bodyContainerClassName='max-h-[70dvh]'
        tableHeaderRowClassName='first:border-b-0'
        getColumnClassName={getPricingColumnClassName}
        renderRow={(row) => (
          <PricingTableRow
            key={row.id}
            model={row.original}
            options={options}
            onModelClick={props.onModelClick}
          />
        )}
      />

      {!props.isLoading && props.models.length > 0 && (
        <DataTablePagination table={table} />
      )}
    </div>
  )
}
