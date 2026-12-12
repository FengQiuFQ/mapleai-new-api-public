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
import { Check, Copy, Loader2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { MaskedValueTrigger } from '@/components/masked-value-display'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'

import { API_KEY_STATUSES } from '../constants'
import type { ApiKey } from '../types'
import { useApiKeys } from './api-keys-provider'

/** Only the dedicated preview may display a full key. */
export function ApiKeyCell(props: { apiKey: ApiKey }) {
  const { t } = useTranslation()
  const apiKeys = useApiKeys()

  const keyId = props.apiKey.id
  const isLoading = Boolean(apiKeys.loadingKeys[keyId])
  const isCopied = apiKeys.copiedKeyId === keyId
  const maskedKey = `sk-${props.apiKey.key}`

  let copyIcon = <Copy className='size-3.5' aria-hidden='true' />
  let copyTooltip = t('Copy API key')
  if (isLoading) {
    copyIcon = <Loader2 className='size-3.5 animate-spin' aria-hidden='true' />
    copyTooltip = t('Loading...')
  } else if (isCopied) {
    copyIcon = <Check className='text-success size-3.5' aria-hidden='true' />
    copyTooltip = t('Copied!')
  }

  return (
    <div className='flex max-w-full min-w-0 items-center'>
      <MaskedValueTrigger
        disabled={isLoading}
        onClick={() => apiKeys.previewSecret(props.apiKey, 'view')}
      >
        <span className='truncate'>{maskedKey}</span>
      </MaskedValueTrigger>
      <Tooltip>
        <TooltipTrigger
          render={
            <Button
              variant='ghost'
              size='icon'
              className='size-7 shrink-0'
              onClick={() => apiKeys.previewSecret(props.apiKey, 'copy')}
              disabled={isLoading}
              aria-label={copyTooltip}
            />
          }
        >
          {copyIcon}
        </TooltipTrigger>
        <TooltipContent>{copyTooltip}</TooltipContent>
      </Tooltip>
    </div>
  )
}

/** Key state as an outlined badge; the icon and label carry the meaning. */
export function ApiKeyStatusBadge(props: { status: number }) {
  const { t } = useTranslation()
  const config = API_KEY_STATUSES[props.status]
  if (!config) return null

  return (
    <StatusBadge
      label={t(config.label)}
      icon={config.icon}
      variant={config.variant}
      copyable={false}
      className='border-border shrink-0 border'
    />
  )
}
