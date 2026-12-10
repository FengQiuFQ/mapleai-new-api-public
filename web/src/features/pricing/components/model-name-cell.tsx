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

import { CopyButton } from '@/components/copy-button'
import { Button } from '@/components/ui/button'
import { toIntlLocale } from '@/i18n/languages'
import { formatCompactNumber } from '@/lib/format'
import { getLobeIcon } from '@/lib/lobe-icon'

import { CAPABILITY_LABEL_KEYS } from '../constants'
import { parseTags } from '../lib/filters'
import type { PricingModel } from '../types'

export interface ModelNameCellProps {
  model: PricingModel
  /** Facts about the shown price, listed after the capability facts. */
  priceNotes: string[]
}

export function ModelNameCell(props: ModelNameCellProps) {
  const { t, i18n } = useTranslation()
  const model = props.model
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const iconKey = model.icon || model.vendor_icon

  const facts: string[] = []
  if (model.context_length && model.context_length > 0) {
    facts.push(
      `${t('Context')} ${formatCompactNumber(model.context_length, locale)}`
    )
  }
  if (model.max_output_tokens && model.max_output_tokens > 0) {
    facts.push(
      `${t('Max output')} ${formatCompactNumber(model.max_output_tokens, locale)}`
    )
  }
  for (const capability of model.capabilities ?? []) {
    facts.push(t(CAPABILITY_LABEL_KEYS[capability] ?? capability))
  }
  if (
    model.input_modalities?.includes('image') &&
    !model.capabilities?.includes('vision')
  ) {
    facts.push(t('Image input'))
  }
  facts.push(...parseTags(model.tags), ...props.priceNotes)
  const factLine = facts.join(' · ')

  return (
    <div className='flex min-w-0 items-center gap-2.5'>
      {iconKey && (
        <span aria-hidden='true' className='text-muted-foreground shrink-0'>
          {getLobeIcon(iconKey, 16)}
        </span>
      )}
      <div className='min-w-0 flex-1'>
        <div className='flex min-w-0 items-start gap-1'>
          {/* The click reaches the row, which opens the model details. */}
          <Button
            variant='ghost'
            title={model.model_name}
            className='h-auto min-w-0 shrink justify-start rounded-sm p-0 text-left whitespace-normal hover:bg-transparent'
          >
            <span className='[overflow-wrap:anywhere]'>{model.model_name}</span>
          </Button>
          {/* Copying must not open the details. */}
          <span className='shrink-0' onClick={(e) => e.stopPropagation()}>
            <CopyButton
              value={model.model_name}
              tooltip={t('Copy model name')}
              className='text-muted-foreground size-6'
              iconClassName='size-3.5'
            />
          </span>
        </div>
        {factLine && (
          <p
            data-table-text='secondary'
            title={factLine}
            className='text-muted-foreground truncate'
          >
            {factLine}
          </p>
        )}
      </div>
    </div>
  )
}
