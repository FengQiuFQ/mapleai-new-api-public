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
import { Search, X } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from '@/components/ui/input-group'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { formatDisplayMultiplier } from '@/features/home/lib/real-multiplier'
import { toIntlLocale } from '@/i18n/languages'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { FILTER_ALL, getSortLabels } from '../constants'
import { getConfiguredGroupRatio } from '../lib/model-helpers'
import type { TokenUnit } from '../types'

type FilterOption = {
  value: string
  label: string
  /** Shown after the label in the list only, such as a group's multiplier. */
  hint?: string
}

function FilterSelect(props: {
  label: string
  value: string
  items: FilterOption[]
  onChange: (value: string) => void
}) {
  return (
    <Select
      items={props.items}
      value={props.value}
      onValueChange={(value) => {
        if (value !== null) props.onChange(value)
      }}
    >
      <SelectTrigger aria-label={props.label} className='max-w-48'>
        <SelectValue />
      </SelectTrigger>
      <SelectContent align='end' alignItemWithTrigger={false}>
        <SelectGroup>
          {props.items.map((item) => (
            <SelectItem key={item.value} value={item.value}>
              {item.label}
              {item.hint && (
                <span className='text-muted-foreground tabular-nums'>
                  {item.hint}
                </span>
              )}
            </SelectItem>
          ))}
        </SelectGroup>
      </SelectContent>
    </Select>
  )
}

export interface PricingFilterBarProps {
  search: string
  onSearchChange: (value: string) => void
  group: string
  groups: string[]
  groupRatios: Record<string, number>
  groupInfo?: Record<string, { platform?: string }>
  onGroupChange: (value: string) => void
  sortBy: string
  onSortChange: (value: string) => void
  tokenUnit: TokenUnit
  onTokenUnitChange: (value: TokenUnit) => void
  /** Omitted when the recharge rate equals the exchange rate: both prices match. */
  showRechargePrice?: boolean
  onRechargePriceChange?: (value: boolean) => void
}

export function PricingFilterBar(props: PricingFilterBarProps) {
  const { t, i18n } = useTranslation()
  useSystemConfigStore((state) => state.config.currency)
  const onRechargePriceChange = props.onRechargePriceChange

  return (
    <div className='flex flex-col gap-2 sm:flex-row sm:items-center'>
      <InputGroup className='sm:flex-1'>
        <InputGroupAddon>
          <Search aria-hidden='true' />
        </InputGroupAddon>
        <InputGroupInput
          value={props.search}
          onChange={(event) => props.onSearchChange(event.target.value)}
          aria-label={t('Search models')}
          placeholder={t('Search model name...')}
        />
        {props.search && (
          <InputGroupAddon align='inline-end'>
            <InputGroupButton
              size='icon-xs'
              aria-label={t('Clear search')}
              onClick={() => props.onSearchChange('')}
            >
              <X aria-hidden='true' />
            </InputGroupButton>
          </InputGroupAddon>
        )}
      </InputGroup>

      <div className='flex flex-wrap items-center gap-2'>
        <FilterSelect
          label={t('Group')}
          value={props.group}
          onChange={props.onGroupChange}
          items={[
            { value: FILTER_ALL, label: t('All Groups') },
            ...props.groups.map((group) => ({
              value: group,
              label: group,
              hint: formatDisplayMultiplier(
                { vendor_name: props.groupInfo?.[group]?.platform },
                getConfiguredGroupRatio(props.groupRatios, group),
                toIntlLocale(i18n.resolvedLanguage || i18n.language)
              ),
            })),
          ]}
        />
        <FilterSelect
          label={t('Sort')}
          value={props.sortBy}
          onChange={props.onSortChange}
          items={Object.entries(getSortLabels(t)).map(([value, label]) => ({
            value,
            label,
          }))}
        />
        <FilterSelect
          label={t('Token unit')}
          value={props.tokenUnit}
          onChange={(value) =>
            props.onTokenUnitChange(value === 'K' ? 'K' : 'M')
          }
          items={[
            { value: 'M', label: t('Per 1M tokens') },
            { value: 'K', label: t('Per 1K tokens') },
          ]}
        />
        {onRechargePriceChange && (
          <FilterSelect
            label={t('Price display mode')}
            value={props.showRechargePrice ? 'recharge' : 'standard'}
            onChange={(value) => onRechargePriceChange(value === 'recharge')}
            items={[
              { value: 'standard', label: t('Standard') },
              { value: 'recharge', label: t('Recharge') },
            ]}
          />
        )}
      </div>
    </div>
  )
}
