import type { UseQueryResult } from '@tanstack/react-query'
import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'

import { useSubsiteResource } from '../hooks/use-subsite-resource'

export function ResourceState({
  query,
  children,
}: {
  query: Pick<UseQueryResult<unknown>, 'isPending' | 'isError' | 'refetch'>
  children: ReactNode
}) {
  if (query.isPending) return <LoadingState />
  if (query.isError) return <ErrorState onRetry={() => void query.refetch()} />
  return children
}

export function SubsiteList<T extends { id: number }>({
  path,
  columns,
}: {
  path: string
  columns: StaticDataTableColumn<T>[]
}) {
  const { t } = useTranslation()
  const [page, setPage] = useState(1)
  const query = useSubsiteResource<T[]>(
    `${path}${path.includes('?') ? '&' : '?'}p=${page}&page_size=25`
  )
  return (
    <ResourceState query={query}>
      <StaticDataTable
        data={query.data ?? []}
        columns={columns}
        getRowKey={(row) => row.id}
        emptyContent={t('No Data')}
      />
      <div className='mt-3 flex items-center justify-end gap-2'>
        <Button
          size='sm'
          variant='outline'
          disabled={page === 1 || query.isFetching}
          onClick={() => setPage((value) => value - 1)}
        >
          {t('Previous')}
        </Button>
        <span className='text-muted-foreground text-sm'>{page}</span>
        <Button
          size='sm'
          variant='outline'
          disabled={(query.data?.length ?? 0) < 25 || query.isFetching}
          onClick={() => setPage((value) => value + 1)}
        >
          {t('Next')}
        </Button>
      </div>
    </ResourceState>
  )
}
