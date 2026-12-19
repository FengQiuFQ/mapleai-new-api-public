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
import { ChevronsUpDown, Loader2 } from 'lucide-react'
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { GroupFreeFastBadge } from '@/components/fast-badge'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { formatDisplayMultiplier } from '@/features/home/lib/real-multiplier'
import { toIntlLocale } from '@/i18n/languages'
import { GROUP_PLATFORM_INFO, getGroupPlatform } from '@/lib/group-provider'
import { handleServerError } from '@/lib/handle-server-error'
import { getLobeIcon } from '@/lib/lobe-icon'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { updateApiKey } from '../api'
import { ERROR_MESSAGES, SUCCESS_MESSAGES } from '../constants'
import {
  AUTO_GROUP,
  buildGroupChangePayload,
  getApiKeyGroupLabel,
  getStoredApiKeyGroupOption,
} from '../lib/api-key-group'
import type { ApiKey } from '../types'
import {
  ApiKeyGroupCombobox,
  type ApiKeyGroupOption,
} from './api-key-group-combobox'
import { useApiKeys } from './api-keys-provider'
import { GroupRatioBadge } from './auto-group-visuals'

type ApiKeyGroupCellProps = {
  apiKey: ApiKey
  /** Groups the user can move the key to. */
  options: ApiKeyGroupOption[]
}

/**
 * The key's group, billing ratio and catalog description. The badge opens a
 * searchable list of the user's groups and moves the key in place.
 */
export function ApiKeyGroupCell(props: ApiKeyGroupCellProps) {
  const { t, i18n } = useTranslation()
  useSystemConfigStore((state) => state.config.currency)
  const apiKeys = useApiKeys()
  const [isSaving, setIsSaving] = useState(false)
  const descriptionId = useId()
  const group = props.apiKey.group?.trim() || ''
  const selectedOption =
    props.options.find((option) => option.value === group) ??
    getStoredApiKeyGroupOption(props.apiKey, t)
  const label = getApiKeyGroupLabel(group, t, selectedOption?.label)
  const description = selectedOption?.desc?.trim()
  const price = group
    ? selectedOption
    : props.options.find((option) => option.inherited)
  const ratio = price?.ratio
  const originalRatio = price?.originalRatio
  const discounted =
    group !== AUTO_GROUP &&
    typeof ratio === 'number' &&
    typeof originalRatio === 'number' &&
    originalRatio > ratio

  // A numeric ratio is shown as-is. Without one, only the two special groups
  // get a word: the user's own group is inherited, Auto is chosen per request.
  let ratioLabel = ''
  if (!group) {
    ratioLabel = t('Inherited')
  } else if (typeof ratio === 'number') {
    ratioLabel = `${formatDisplayMultiplier({ vendor_name: price?.platform }, ratio, toIntlLocale(i18n.resolvedLanguage || i18n.language))} ${t('Multiplier')}`
  } else if (group === AUTO_GROUP && ratio) {
    ratioLabel = t('Auto')
  }

  const handleChange = async (nextGroup: string) => {
    if (nextGroup === group) return

    setIsSaving(true)
    try {
      const result = await updateApiKey(
        buildGroupChangePayload(props.apiKey, nextGroup)
      )
      if (result.success) {
        toast.success(t(SUCCESS_MESSAGES.GROUP_CHANGED))
        apiKeys.triggerRefresh()
      } else {
        handleServerError(result, t(ERROR_MESSAGES.GROUP_CHANGE_FAILED))
      }
    } catch (error) {
      handleServerError(error, t(ERROR_MESSAGES.GROUP_CHANGE_FAILED))
    } finally {
      setIsSaving(false)
    }
  }

  return (
    <div className='min-w-0 space-y-1.5'>
      <ApiKeyGroupCombobox
        options={props.options}
        value={group}
        onValueChange={handleChange}
        contentClassName='w-[min(42rem,calc(100vw-2rem))]'
        trigger={
          <Button
            type='button'
            variant='ghost'
            size='sm'
            disabled={isSaving || props.options.length === 0}
            aria-label={`${t('Change group')}: ${label}`}
            aria-describedby={description ? descriptionId : undefined}
            data-api-key-group={group || 'inherited'}
            className='-ms-2 h-7 max-w-full min-w-0 justify-start gap-1 px-2 font-normal'
          />
        }
        triggerContent={
          <>
            <Badge
              variant='outline'
              className='max-w-full min-w-0 shrink gap-1.5'
            >
              {selectedOption && group !== AUTO_GROUP && (
                <span aria-hidden='true' className='shrink-0'>
                  {getLobeIcon(
                    GROUP_PLATFORM_INFO[
                      getGroupPlatform(selectedOption.platform)
                    ].icon,
                    14
                  )}
                </span>
              )}
              <span className='truncate'>{label}</span>
              {ratioLabel && (!discounted || !group) && (
                <span className='text-muted-foreground shrink-0 tabular-nums'>
                  {ratioLabel}
                </span>
              )}
            </Badge>
            {isSaving ? (
              <Loader2 aria-hidden='true' className='size-3.5 animate-spin' />
            ) : (
              <ChevronsUpDown
                aria-hidden='true'
                className='size-3.5 opacity-50'
              />
            )}
          </>
        }
      />
      {discounted && (
        <GroupRatioBadge
          ratio={ratio}
          originalRatio={originalRatio}
          platform={price?.platform}
        />
      )}
      {selectedOption && group !== AUTO_GROUP && (
        <GroupFreeFastBadge {...selectedOption} />
      )}
      {description && (
        <p
          id={descriptionId}
          data-slot='group-description'
          className='text-muted-foreground max-w-72 text-xs leading-relaxed wrap-anywhere whitespace-pre-line'
        >
          {description}
        </p>
      )}
    </div>
  )
}
