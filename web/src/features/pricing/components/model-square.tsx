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
import { SearchX } from 'lucide-react'
import { useCallback, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { Button } from '@/components/ui/button'

import { EXCLUDED_GROUPS } from '../constants'
import { useFilters } from '../hooks/use-filters'
import { usePricingData } from '../hooks/use-pricing-data'
import { getConfiguredGroupRatio } from '../lib/model-helpers'
import { GroupCard } from './group-card'
import { ModelDetailsDrawer } from './model-details'
import { PricingFilterBar } from './pricing-filter-bar'
import { PricingTable } from './pricing-table'
import { VendorTabs } from './vendor-tabs'

/**
 * The model square itself, without a page shell: search and filters, vendor
 * tabs, the selected group and the price table.
 */
export function ModelSquare() {
  const { t } = useTranslation()
  const [selectedModelName, setSelectedModelName] = useState<string | null>(
    null
  )
  const pricing = usePricingData()
  const filters = useFilters(pricing.models, pricing.modelOrder)

  const selectedModel = useMemo(
    () =>
      pricing.models.find((model) => model.model_name === selectedModelName) ??
      null,
    [pricing.models, selectedModelName]
  )

  const groups = useMemo(
    () =>
      Object.keys(pricing.usableGroup).filter(
        (group) => !EXCLUDED_GROUPS.includes(group)
      ),
    [pricing.usableGroup]
  )
  const selectedGroup = groups.find((group) => group === filters.groupFilter)

  const handleModelClick = useCallback((modelName: string) => {
    setSelectedModelName(modelName)
  }, [])

  // Both prices match when a recharge costs the plain exchange rate.
  const hasRechargePrice = pricing.priceRate !== pricing.usdExchangeRate

  let emptyState = (
    <EmptyState
      icon={SearchX}
      title={t('No models found')}
      description={
        filters.searchInput.trim()
          ? t(
              'No results for "{{query}}". Try adjusting your search or filters.',
              { query: filters.searchInput }
            )
          : t('No models match your current filters.')
      }
      action={
        filters.hasActiveFilters && (
          <Button variant='outline' size='sm' onClick={filters.clearFilters}>
            {t('Clear all filters')}
          </Button>
        )
      }
    />
  )
  if (pricing.models.length === 0) {
    emptyState = <EmptyState title={t('No models available')} />
  }

  return (
    <div className='flex flex-col gap-4'>
      {pricing.models.length > 0 && (
        <p className='text-muted-foreground text-sm'>
          {t('This site currently has {{count}} models enabled', {
            count: pricing.models.length,
          })}
        </p>
      )}

      {pricing.error ? (
        <ErrorState
          title={t('Failed to load models')}
          onRetry={() => void pricing.refetch()}
        />
      ) : (
        <>
          <PricingFilterBar
            search={filters.searchInput}
            onSearchChange={filters.setSearchInput}
            group={filters.groupFilter}
            groups={groups}
            groupRatios={pricing.groupRatio}
            groupInfo={pricing.groupInfo}
            onGroupChange={filters.setGroupFilter}
            sortBy={filters.sortBy}
            onSortChange={filters.setSortBy}
            tokenUnit={filters.tokenUnit}
            onTokenUnitChange={filters.setTokenUnit}
            showRechargePrice={filters.showRechargePrice}
            onRechargePriceChange={
              hasRechargePrice ? filters.setShowRechargePrice : undefined
            }
          />

          <VendorTabs
            vendors={pricing.vendors}
            models={pricing.models}
            value={filters.vendorFilter}
            onChange={filters.setVendorFilter}
          />

          {selectedGroup && (
            <GroupCard
              group={selectedGroup}
              ratio={getConfiguredGroupRatio(pricing.groupRatio, selectedGroup)}
              platform={pricing.groupInfo?.[selectedGroup]?.platform}
              description={pricing.usableGroup[selectedGroup]}
              free_fast_enabled={
                pricing.groupInfo?.[selectedGroup]?.free_fast_enabled
              }
              free_fast_start_time={
                pricing.groupInfo?.[selectedGroup]?.free_fast_start_time
              }
              free_fast_end_time={
                pricing.groupInfo?.[selectedGroup]?.free_fast_end_time
              }
            />
          )}

          <PricingTable
            models={filters.filteredModels}
            isLoading={pricing.isLoading}
            priceRate={pricing.priceRate}
            usdExchangeRate={pricing.usdExchangeRate}
            tokenUnit={filters.tokenUnit}
            showRechargePrice={filters.showRechargePrice}
            selectedGroup={filters.groupFilter}
            selectedVendor={filters.vendorFilter}
            emptyContent={emptyState}
            onModelClick={handleModelClick}
          />
        </>
      )}

      {selectedModel && (
        <ModelDetailsDrawer
          open
          onOpenChange={(open) => {
            if (!open) setSelectedModelName(null)
          }}
          model={selectedModel}
          groupRatio={pricing.groupRatio}
          groupLabels={pricing.groupLabels}
          usableGroup={pricing.usableGroup}
          endpointMap={
            pricing.endpointMap as Record<
              string,
              { path?: string; method?: string }
            >
          }
          autoGroups={pricing.autoGroups}
          priceRate={pricing.priceRate}
          usdExchangeRate={pricing.usdExchangeRate}
          tokenUnit={filters.tokenUnit}
          showRechargePrice={filters.showRechargePrice}
        />
      )}
    </div>
  )
}
