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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { MaskedValueTrigger } from '@/components/masked-value-display'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { copyToClipboard } from '@/lib/copy-to-clipboard'

import { API_KEY_STATUSES } from '../constants'
import type { ApiKey } from '../types'
import { useApiKeys } from './api-keys-provider'

/**
 * Masked key with on-demand reveal and copy. The list only carries the masked
 * value; the real key is requested when the user opens the popover or copies.
 */
export function ApiKeyCell(props: { apiKey: ApiKey }) {
  const { t } = useTranslation()
  const apiKeys = useApiKeys()
  const [popoverOpen, setPopoverOpen] = useState(false)

  const keyId = props.apiKey.id
  const isLoading = Boolean(apiKeys.loadingKeys[keyId])
  const resolvedFullKey = apiKeys.resolvedKeys[keyId]
  const isCopied = apiKeys.copiedKeyId === keyId
  const maskedKey = `sk-${props.apiKey.key}`

  const handlePopoverOpen = (open: boolean) => {
    if (!open || resolvedFullKey) {
      setPopoverOpen(open)
      return
    }
    apiKeys.manageSecret(props.apiKey)
  }

  const handleCopy = async () => {
    const realKey = resolvedFullKey || (await apiKeys.resolveRealKey(keyId))
    if (!realKey) return

    const ok = await copyToClipboard(realKey)
    if (ok) apiKeys.markKeyCopied(keyId)
  }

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
      <Popover open={popoverOpen} onOpenChange={handlePopoverOpen}>
        <PopoverTrigger render={<MaskedValueTrigger />}>
          <span className='truncate'>{maskedKey}</span>
        </PopoverTrigger>
        <PopoverContent
          className='w-auto max-w-[min(90vw,28rem)]'
          align='start'
        >
          <div className='space-y-2'>
            <p className='text-muted-foreground text-xs'>{t('Full API Key')}</p>
            {isLoading ? (
              <div className='flex items-center gap-2 py-2'>
                <Loader2 className='size-3.5 animate-spin' aria-hidden='true' />
                <span className='text-muted-foreground text-xs'>
                  {t('Loading...')}
                </span>
              </div>
            ) : (
              <Input
                readOnly
                value={resolvedFullKey || maskedKey}
                autoFocus
                onFocus={(e) => e.target.select()}
                className='bg-muted/50 w-full min-w-[280px] rounded-md border px-3 py-2 font-mono text-xs outline-none'
              />
            )}
          </div>
        </PopoverContent>
      </Popover>
      <Tooltip>
        <TooltipTrigger
          render={
            <Button
              variant='ghost'
              size='icon'
              className='size-7 shrink-0'
              onClick={handleCopy}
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
