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
import { useId } from 'react'
import { useTranslation } from 'react-i18next'

import { Label } from '@/components/ui/label'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import {
  KEY_PROVIDERS,
  KEY_PROVIDER_ICONS,
  KEY_PROVIDER_LABELS,
  type KeyProvider,
} from '@/lib/group-provider'
import { getLobeIcon } from '@/lib/lobe-icon'

// Category selection is presentation only; route identities stay in the catalog.
export function ChannelCategoryPicker(props: {
  value: KeyProvider
  counts: Partial<Record<KeyProvider, number>>
  onChange: (provider: KeyProvider) => void
}) {
  const { t, i18n } = useTranslation()
  const id = useId()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  return (
    <RadioGroup
      aria-label={t('Provider category')}
      value={props.value}
      onValueChange={(value) => {
        const provider = KEY_PROVIDERS.find((item) => item === value)
        if (provider) props.onChange(provider)
      }}
      className='grid grid-cols-2 gap-2.5 sm:grid-cols-4'
    >
      {KEY_PROVIDERS.map((provider) => (
        <Label
          key={provider}
          htmlFor={`${id}-${provider}`}
          className='maple-press hover:bg-muted/40 has-data-checked:border-foreground has-data-checked:bg-muted has-data-checked:ring-foreground relative flex min-h-24 min-w-0 cursor-pointer flex-col items-center justify-center gap-2 rounded-xl border p-3 text-center transition-colors has-data-checked:ring-1'
        >
          <RadioGroupItem
            id={`${id}-${provider}`}
            value={provider}
            className='absolute top-2 right-2'
          />
          <span aria-hidden='true' className='flex items-center gap-1.5'>
            {KEY_PROVIDER_ICONS[provider].map((icon) => (
              <span
                key={icon}
                className='bg-muted/60 flex size-8 items-center justify-center rounded-lg'
              >
                {getLobeIcon(icon, 24)}
              </span>
            ))}
          </span>
          <span className='flex max-w-full min-w-0 items-center gap-2 text-sm font-semibold'>
            <span className='truncate'>{t(KEY_PROVIDER_LABELS[provider])}</span>
            <span
              aria-hidden='true'
              className='text-muted-foreground text-xs font-normal tabular-nums'
            >
              {formatNumber(props.counts[provider] ?? 0, locale)}
            </span>
          </span>
        </Label>
      ))}
    </RadioGroup>
  )
}
