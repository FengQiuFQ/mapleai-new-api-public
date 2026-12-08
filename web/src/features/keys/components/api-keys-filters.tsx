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
import { useTranslation } from 'react-i18next'

import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'

import { API_KEY_STATUS_OPTIONS } from '../constants'
import { getApiKeyGroupLabel } from '../lib/api-key-group'

const ALL_VALUE = 'all'
// Group names are free text and may be empty, so they are namespaced to stay
// distinct from the "all" option.
const GROUP_VALUE_PREFIX = 'group:'

type ApiKeysFiltersProps = {
  groupOptions: string[]
  group: string | null
  onGroupChange: (group: string | null) => void
  status: string | null
  onStatusChange: (status: string | null) => void
}

/** Group and status selects of the list's filter row. */
export function ApiKeysFilters(props: ApiKeysFiltersProps) {
  const { t } = useTranslation()
  const selectedStatus = API_KEY_STATUS_OPTIONS.find(
    (option) => option.value === props.status
  )

  return (
    <div className='flex w-full min-w-0 gap-2 sm:w-auto sm:gap-3'>
      {props.groupOptions.length > 0 && (
        <Select
          value={
            props.group === null
              ? ALL_VALUE
              : `${GROUP_VALUE_PREFIX}${props.group}`
          }
          onValueChange={(value) => {
            const isGroup =
              typeof value === 'string' && value.startsWith(GROUP_VALUE_PREFIX)
            props.onGroupChange(
              isGroup ? value.slice(GROUP_VALUE_PREFIX.length) : null
            )
          }}
        >
          <SelectTrigger
            aria-label={t('Group')}
            className='min-w-0 flex-1 sm:w-40 sm:flex-none'
          >
            <SelectValue className='min-w-0'>
              <span className='truncate'>
                {props.group === null
                  ? t('All Groups')
                  : getApiKeyGroupLabel(props.group, t)}
              </span>
            </SelectValue>
          </SelectTrigger>
          <SelectContent
            alignItemWithTrigger={false}
            className='max-w-[calc(100vw-2rem)]'
          >
            <SelectGroup>
              <SelectItem value={ALL_VALUE}>{t('All Groups')}</SelectItem>
              {props.groupOptions.map((group) => (
                <SelectItem key={group} value={`${GROUP_VALUE_PREFIX}${group}`}>
                  {getApiKeyGroupLabel(group, t)}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
      )}

      <Select
        value={props.status ?? ALL_VALUE}
        onValueChange={(value) => {
          const isStatus = typeof value === 'string' && value !== ALL_VALUE
          props.onStatusChange(isStatus ? value : null)
        }}
      >
        <SelectTrigger
          aria-label={t('Status')}
          className='min-w-0 flex-1 sm:w-40 sm:flex-none'
        >
          <SelectValue className='min-w-0'>
            <span className='truncate'>
              {selectedStatus ? t(selectedStatus.label) : t('All Status')}
            </span>
          </SelectValue>
        </SelectTrigger>
        <SelectContent alignItemWithTrigger={false}>
          <SelectGroup>
            <SelectItem value={ALL_VALUE}>{t('All Status')}</SelectItem>
            {API_KEY_STATUS_OPTIONS.map((option) => (
              <SelectItem key={option.value} value={option.value}>
                {t(option.label)}
              </SelectItem>
            ))}
          </SelectGroup>
        </SelectContent>
      </Select>
    </div>
  )
}
