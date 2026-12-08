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
import { useQuery } from '@tanstack/react-query'
import { getRouteApi } from '@tanstack/react-router'
import type {
  ColumnFiltersState,
  OnChangeFn,
  VisibilityState,
} from '@tanstack/react-table'
import { useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { useDataTable } from '@/components/data-table'
import { useTableUrlState } from '@/hooks/use-table-url-state'
import { handleServerError } from '@/lib/handle-server-error'
import { createServerError } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { getApiKeys, searchApiKeys } from '../api'
import { useApiKeysColumns } from '../components/api-keys-columns'
import { useApiKeys } from '../components/api-keys-provider'
import { ERROR_MESSAGES } from '../constants'
import type { ApiKey } from '../types'
import { keyActorScope, useKeyActorScope } from './use-key-actor-scope'
import { useRollingUsageByKey } from './use-rolling-usage-by-key'
import { useUserGroupOptions } from './use-user-groups'

const route = getRouteApi('/_authenticated/keys/')
// Versioned: the column set changed, so visibility saved for the previous
// layout must not hide columns of this one.
const COLUMN_VISIBILITY_STORAGE_KEY = 'api-keys:column-visibility:v2'
// Last use is one click away in the columns menu rather than on by default.
const INITIAL_COLUMN_VISIBILITY: VisibilityState = { accessed_time: false }
const STATUS_FILTER_ID = 'status'
const GROUP_FILTER_ID = 'group'
const KEY_PREFIX = 'sk-'
const NO_KEYS: ApiKey[] = []

/**
 * State of the API keys list: ephemeral search, URL-backed status and paging,
 * the in-page group filter, the list request and the table instance. Lives above
 * the page layout so the top-bar actions and the table share one table.
 */
export function useApiKeysTable() {
  const { t } = useTranslation()
  const { refreshTrigger } = useApiKeys()
  const actorScope = useKeyActorScope()
  const routeSearch = route.useSearch()
  const navigate = route.useNavigate()
  const [searchText, setSearchText] = useState(
    () =>
      routeSearch.filter ||
      (routeSearch.token
        ? `${KEY_PREFIX}${routeSearch.token.replace(/^sk-/, '')}`
        : '')
  )
  const keyRequest = useRef<AbortController | null>(null)
  const [keyResult, setKeyResult] = useState<{
    actorScope: string
    items: ApiKey[]
    total: number
  } | null>(null)
  const [keyLoading, setKeyLoading] = useState(false)
  const userGroups = useUserGroupOptions()
  const [now, setNow] = useState(() => Date.now())
  const [groupFilter, setGroupFilter] = useState<string | null>(null)
  const todayUsage = useRollingUsageByKey(now, refreshTrigger)
  const columns = useApiKeysColumns(now, todayUsage, userGroups)

  useEffect(() => {
    if (!routeSearch.filter && !routeSearch.token) return
    void navigate({
      replace: true,
      search: (previous) => {
        const next = { ...previous }
        delete next.filter
        delete next.token
        return next
      },
    })
  }, [navigate, routeSearch.filter, routeSearch.token])

  useEffect(() => {
    const unsubscribe = useAuthStore.subscribe((state, previous) => {
      if (keyActorScope(state.auth) !== keyActorScope(previous.auth)) {
        keyRequest.current?.abort()
        keyRequest.current = null
        setSearchText('')
        setKeyResult(null)
        setKeyLoading(false)
      }
    })
    return () => {
      unsubscribe()
      keyRequest.current?.abort()
      keyRequest.current = null
    }
  }, [])

  useEffect(() => {
    const intervalId = window.setInterval(() => {
      setNow(Date.now())
    }, 30_000)

    return () => window.clearInterval(intervalId)
  }, [])

  const urlState = useTableUrlState({
    search: routeSearch,
    navigate,
    pagination: { defaultPage: 1, defaultPageSize: 20 },
    globalFilter: { enabled: false },
    columnFilters: [
      { columnId: STATUS_FILTER_ID, searchKey: 'status', type: 'array' },
    ],
  })

  // One box searches both fields: text that looks like a key is matched
  // against keys, anything else against names.
  const trimmedSearch = searchText.trim()
  const isKeySearch = trimmedSearch.toLowerCase().startsWith(KEY_PREFIX)
  const keyword = isKeySearch ? '' : trimmedSearch
  const shouldSearch = Boolean(trimmedSearch)
  const page = urlState.pagination.pageIndex + 1
  const pageSize = urlState.pagination.pageSize
  const statusFilterValue = urlState.columnFilters.find(
    (filter) => filter.id === STATUS_FILTER_ID
  )?.value
  const statusFilter =
    Array.isArray(statusFilterValue) && typeof statusFilterValue[0] === 'string'
      ? statusFilterValue[0]
      : null
  const filters = {
    status: statusFilter ?? undefined,
    group: groupFilter ?? undefined,
  }

  // eslint-disable-next-line @tanstack/query/exhaustive-deps
  const query = useQuery({
    queryKey: [
      'keys',
      actorScope,
      page,
      pageSize,
      keyword,
      statusFilter,
      groupFilter,
      refreshTrigger,
    ],
    enabled: !isKeySearch,
    queryFn: async () => {
      const result = keyword
        ? await searchApiKeys({
            keyword,
            p: page,
            size: pageSize,
            ...filters,
          })
        : await getApiKeys({ p: page, size: pageSize, ...filters })

      if (!result.success) {
        throw createServerError(
          result,
          t(
            shouldSearch
              ? ERROR_MESSAGES.SEARCH_FAILED
              : ERROR_MESSAGES.LOAD_FAILED
          )
        )
      }

      return {
        items: result.data?.items || [],
        total: result.data?.total || 0,
      }
    },
    placeholderData: (previousData, previousQuery) =>
      previousQuery?.queryKey[1] === actorScope ? previousData : undefined,
  })

  useEffect(() => {
    if (!isKeySearch) {
      setKeyResult(null)
      setKeyLoading(false)
      return
    }
    const controller = new AbortController()
    keyRequest.current = controller
    setKeyLoading(true)
    void (async () => {
      try {
        const result = await searchApiKeys(
          {
            token: trimmedSearch,
            p: page,
            size: pageSize,
            status: statusFilter ?? undefined,
            group: groupFilter ?? undefined,
          },
          controller.signal
        )
        if (controller.signal.aborted || keyRequest.current !== controller) {
          return
        }
        if (!result.success) {
          throw createServerError(result, t(ERROR_MESSAGES.SEARCH_FAILED))
        }
        setKeyResult({
          actorScope,
          items: result.data?.items ?? [],
          total: result.data?.total ?? 0,
        })
      } catch (error) {
        if (!controller.signal.aborted && keyRequest.current === controller) {
          setKeyResult(null)
          handleServerError(error)
        }
      } finally {
        if (!controller.signal.aborted && keyRequest.current === controller) {
          setKeyLoading(false)
        }
      }
    })()
    return () => {
      controller.abort()
      if (keyRequest.current === controller) keyRequest.current = null
    }
  }, [
    actorScope,
    isKeySearch,
    trimmedSearch,
    page,
    pageSize,
    statusFilter,
    groupFilter,
    refreshTrigger,
    t,
  ])

  const currentKeyResult =
    keyResult?.actorScope === actorScope ? keyResult : null
  const displayData = isKeySearch ? currentKeyResult : query.data
  const apiKeys = displayData?.items ?? NO_KEYS

  // Filters are applied before server pagination, including secondary Auto routes.
  const columnFilters = useMemo<ColumnFiltersState>(
    () =>
      groupFilter === null
        ? urlState.columnFilters
        : [
            ...urlState.columnFilters,
            { id: GROUP_FILTER_ID, value: groupFilter },
          ],
    [urlState.columnFilters, groupFilter]
  )

  const handleColumnFiltersChange: OnChangeFn<ColumnFiltersState> = (
    updater
  ) => {
    const next =
      typeof updater === 'function' ? updater(columnFilters) : updater
    const nextGroup = next.find((filter) => filter.id === GROUP_FILTER_ID)
    setGroupFilter(
      typeof nextGroup?.value === 'string' ? nextGroup.value : null
    )
    urlState.onColumnFiltersChange(
      next.filter((filter) => filter.id !== GROUP_FILTER_ID)
    )
  }

  const handleSearchChange: OnChangeFn<string> = (updater) => {
    const next = typeof updater === 'function' ? updater(searchText) : updater
    setSearchText(next)
    urlState.onPaginationChange((previous) => ({ ...previous, pageIndex: 0 }))
  }

  const { table } = useDataTable({
    data: apiKeys,
    columns,
    enableRowSelection: true,
    columnFilters,
    initialColumnVisibility: INITIAL_COLUMN_VISIBILITY,
    columnVisibilityStorageKey: COLUMN_VISIBILITY_STORAGE_KEY,
    globalFilter: searchText,
    pagination: urlState.pagination,
    globalFilterFn: () => true,
    onPaginationChange: urlState.onPaginationChange,
    onGlobalFilterChange: handleSearchChange,
    onColumnFiltersChange: handleColumnFiltersChange,
    manualPagination: true,
    manualFiltering: true,
    totalCount: displayData?.total || 0,
    ensurePageInRange: urlState.ensurePageInRange,
  })

  // Every group the user may assign, plus any group a loaded key already has.
  const groupOptions = useMemo(() => {
    const groups = new Set(userGroups.map((group) => group.value))
    for (const apiKey of apiKeys) groups.add(apiKey.group ?? '')
    if (groupFilter !== null) groups.add(groupFilter)
    return [...groups].sort((a, b) => a.localeCompare(b))
  }, [userGroups, apiKeys, groupFilter])

  return {
    table,
    columns,
    now,
    isLoading: isKeySearch ? keyLoading && !currentKeyResult : query.isLoading,
    isFetching: isKeySearch ? keyLoading : query.isFetching,
    /** Keys matching the current search; undefined until the first response. */
    total: displayData?.total,
    hasActiveFilters:
      shouldSearch || statusFilter !== null || groupFilter !== null,
    groupOptions,
    groupFilter,
    setGroupFilter: (group: string | null) => {
      setGroupFilter(group)
      urlState.onPaginationChange((previous) => ({ ...previous, pageIndex: 0 }))
    },
    statusFilter,
    setStatusFilter: (status: string | null) => {
      urlState.onPaginationChange((previous) => ({ ...previous, pageIndex: 0 }))
      table
        .getColumn(STATUS_FILTER_ID)
        ?.setFilterValue(status === null ? undefined : [status])
    },
  }
}

export type ApiKeysListModel = ReturnType<typeof useApiKeysTable>
