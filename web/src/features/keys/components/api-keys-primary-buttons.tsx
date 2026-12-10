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
import { Link } from '@tanstack/react-router'
import type { Table } from '@tanstack/react-table'
import { BookOpen, Plus, RefreshCw } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { DataTableViewOptions } from '@/components/data-table'
import { Button } from '@/components/ui/button'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { AgentSetupButton } from '@/features/connect/components/agent-setup-button'
import { useMediaQuery } from '@/hooks'
import { cn } from '@/lib/utils'

import type { ApiKey } from '../types'
import { useApiKeys } from './api-keys-provider'

type ApiKeysPrimaryButtonsProps = {
  table: Table<ApiKey>
  isFetching: boolean
}

/** Page actions: refresh, column visibility, setup guide and the one primary. */
export function ApiKeysPrimaryButtons(props: ApiKeysPrimaryButtonsProps) {
  const { t } = useTranslation()
  const apiKeys = useApiKeys()
  // The phone layout is a card list, which has no columns to toggle.
  const isMobile = useMediaQuery('(max-width: 640px)')

  return (
    <div className='flex flex-wrap items-center justify-end gap-2'>
      <Tooltip>
        <TooltipTrigger
          render={
            <Button
              variant='outline'
              size='icon'
              onClick={apiKeys.triggerRefresh}
              disabled={props.isFetching}
              aria-label={t('Refresh')}
            />
          }
        >
          <RefreshCw
            aria-hidden='true'
            className={cn(props.isFetching && 'animate-spin')}
          />
        </TooltipTrigger>
        <TooltipContent>{t('Refresh')}</TooltipContent>
      </Tooltip>
      {!isMobile && <DataTableViewOptions table={props.table} />}
      <Button variant='outline' render={<Link to='/connect' />}>
        <BookOpen aria-hidden='true' />
        {t('Agent setup guide')}
      </Button>
      <AgentSetupButton />
      <Button onClick={() => apiKeys.setOpen('create')}>
        <Plus aria-hidden='true' />
        {t('Create key')}
      </Button>
    </div>
  )
}
