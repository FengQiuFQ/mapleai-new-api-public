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
import { useFormContext } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { MultiSelect } from '@/components/multi-select'
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Skeleton } from '@/components/ui/skeleton'
import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

import type { ChannelFormValues } from '../lib/channel-form'
import {
  getChannelGroupOptions,
  type ChannelGroupCatalog,
} from '../lib/channel-groups'
import { GroupCatalogManager } from './group-catalog-manager'

export function ChannelGroupFields(props: {
  groups: string[]
  loading: boolean
  open: boolean
}) {
  const { t } = useTranslation()
  const form = useFormContext<ChannelFormValues>()
  const selected = form.watch('group') ?? []
  const catalog = useQuery({
    queryKey: ['group-catalog'],
    enabled: props.open,
    meta: { errorToast: false },
    queryFn: async () =>
      requireServerSuccess(
        (
          await api.get<{ success: boolean; data: ChannelGroupCatalog }>(
            '/api/channel/group-catalog'
          )
        ).data
      ),
  })
  const options = getChannelGroupOptions(
    props.groups,
    selected,
    catalog.data?.data.groups ?? []
  )

  return (
    <div className='border-border/60 min-w-0 space-y-4 rounded-lg border p-4'>
      <FormField
        control={form.control}
        name='group'
        render={({ field }) => (
          <FormItem className='space-y-3'>
            <div className='space-y-1'>
              <FormLabel required>{t('Public channel groups')}</FormLabel>
              <FormDescription>
                {t(
                  'API keys use the public group name and description. Edit the group below to update what users see.'
                )}
              </FormDescription>
            </div>
            <FormControl>
              {props.loading ? (
                <Skeleton className='h-10 w-full' />
              ) : (
                <MultiSelect
                  options={options}
                  selected={field.value}
                  onChange={field.onChange}
                  placeholder={t('Select groups')}
                />
              )}
            </FormControl>
            <FormMessage />
          </FormItem>
        )}
      />
      {catalog.isError && (
        <ErrorState
          title={t('Could not load group display settings')}
          onRetry={() => void catalog.refetch()}
        />
      )}
      {selected.map((value) => {
        const display = catalog.data?.data.groups.find(
          (row) => row.value === value
        )
        if (!display) return null
        return (
          <div
            key={value}
            className='border-border/60 min-w-0 space-y-2 border-t pt-3'
          >
            <div className='flex min-w-0 flex-wrap items-center justify-between gap-2'>
              <span className='min-w-0 text-sm font-medium break-words'>
                {display.label}
              </span>
              <GroupCatalogManager
                initialGroup={value}
                groupLabel={display.label}
              />
            </div>
            {(display.description ?? display.default_description) && (
              <p className='text-muted-foreground text-xs break-words whitespace-pre-wrap'>
                {display.description ?? display.default_description}
              </p>
            )}
            <p className='text-muted-foreground text-xs break-all'>
              {t('Routing group')}: {value}
            </p>
          </div>
        )
      })}
    </div>
  )
}
