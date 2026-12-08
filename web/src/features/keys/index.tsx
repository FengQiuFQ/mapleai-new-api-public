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

import { SectionPageLayout } from '@/components/layout'
import { Badge } from '@/components/ui/badge'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import { ApiKeysDialogs } from './components/api-keys-dialogs'
import { ApiKeysPrimaryButtons } from './components/api-keys-primary-buttons'
import { ApiKeysProvider } from './components/api-keys-provider'
import { ApiKeysTable } from './components/api-keys-table'
import { useApiKeysTable } from './hooks/use-api-keys-table'

export function ApiKeys() {
  return (
    <ApiKeysProvider>
      <ApiKeysPage />
      <ApiKeysDialogs />
    </ApiKeysProvider>
  )
}

/**
 * Owns the list state above the layout slots, because the top-bar actions
 * (column visibility) and the table below act on the same table instance.
 */
function ApiKeysPage() {
  const { t, i18n } = useTranslation()
  const list = useApiKeysTable()

  return (
    <SectionPageLayout fixedContent>
      <SectionPageLayout.Title>
        <span className='inline-flex min-w-0 items-center gap-2'>
          <span className='truncate'>{t('API Keys')}</span>
          {list.total !== undefined && (
            <Badge variant='outline' className='shrink-0 tabular-nums'>
              {formatNumber(
                list.total,
                toIntlLocale(i18n.resolvedLanguage || i18n.language)
              )}
            </Badge>
          )}
        </span>
      </SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <ApiKeysPrimaryButtons
          table={list.table}
          isFetching={list.isFetching}
        />
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <ApiKeysTable list={list} />
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
