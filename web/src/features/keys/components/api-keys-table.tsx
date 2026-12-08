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
import { KeyRound, Plus } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import {
  DISABLED_ROW_DESKTOP,
  DataTablePage,
  DataTableToolbar,
} from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import { Button } from '@/components/ui/button'

import { API_KEY_STATUS } from '../constants'
import type { ApiKeysListModel } from '../hooks/use-api-keys-table'
import { getApiKeyDisplayStatus } from '../lib/api-key-status'
import { ApiEndpointChips } from './api-endpoint-chips'
import { ApiKeysFilters } from './api-keys-filters'
import { ApiKeysMobileList } from './api-keys-mobile-list'
import { useApiKeys } from './api-keys-provider'
import { DataTableBulkActions } from './data-table-bulk-actions'
import { TwoFactorReminder } from './two-factor-reminder'

/**
 * The 2FA reminder, one filter row (search, group, status and the API
 * endpoint) and the keys table, which becomes cards on phones.
 */
export function ApiKeysTable(props: { list: ApiKeysListModel }) {
  const { t } = useTranslation()
  const apiKeys = useApiKeys()
  const list = props.list

  const toolbar = (
    <>
      <TwoFactorReminder />
      <DataTableToolbar
        table={list.table}
        searchPlaceholder={t('Search name or key')}
        searchDebounceMs={500}
        hideViewOptions
        additionalSearch={
          <ApiKeysFilters
            groupOptions={list.groupOptions}
            group={list.groupFilter}
            onGroupChange={list.setGroupFilter}
            status={list.statusFilter}
            onStatusChange={list.setStatusFilter}
          />
        }
        preActions={<ApiEndpointChips />}
      />
    </>
  )

  // Without any key there is nothing to filter: an invitation to create the
  // first one takes the table's place.
  if (!list.isLoading && list.total === 0 && !list.hasActiveFilters) {
    return (
      <div className='flex h-full min-h-0 flex-col gap-2.5 sm:gap-3'>
        {toolbar}
        <EmptyState
          bordered
          icon={KeyRound}
          title={t('No API keys yet')}
          description={t('Create a key to start sending requests.')}
          action={
            <Button onClick={() => apiKeys.setOpen('create')}>
              <Plus aria-hidden='true' />
              {t('Create key')}
            </Button>
          }
        />
      </div>
    )
  }

  // With a filter on, an empty list means nothing matches it.
  const emptyTitle = t('No API Keys Found')
  const emptyDescription = t('No records found. Try adjusting your filters.')

  return (
    <DataTablePage
      table={list.table}
      columns={list.columns}
      isLoading={list.isLoading}
      isFetching={list.isFetching}
      emptyTitle={emptyTitle}
      emptyDescription={emptyDescription}
      skeletonKeyPrefix='api-keys-skeleton'
      applyHeaderSize
      toolbar={toolbar}
      mobile={
        <ApiKeysMobileList
          table={list.table}
          now={list.now}
          isLoading={list.isLoading}
          emptyTitle={emptyTitle}
          emptyDescription={emptyDescription}
        />
      }
      getRowClassName={(row) =>
        getApiKeyDisplayStatus(row.original, list.now) ===
        API_KEY_STATUS.ENABLED
          ? undefined
          : DISABLED_ROW_DESKTOP
      }
      bulkActions={<DataTableBulkActions table={list.table} />}
    />
  )
}
