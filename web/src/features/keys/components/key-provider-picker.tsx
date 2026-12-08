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
import {
  KEY_PROVIDERS,
  KEY_PROVIDER_LABELS,
  KEY_PROVIDER_ICONS,
  getKeyProvider,
  type KeyProvider,
} from '@/lib/group-provider'
import { getLobeIcon } from '@/lib/lobe-icon'
import { cn } from '@/lib/utils'

import type { ApiKeyGroupOption } from './api-key-group-combobox'

interface KeyProviderPickerProps {
  value: KeyProvider | null
  options: ApiKeyGroupOption[]
  onChange: (value: KeyProvider) => void
}

export function KeyProviderPicker(props: KeyProviderPickerProps) {
  const { t } = useTranslation()
  const id = useId()
  return (
    <fieldset className='min-w-0 space-y-2.5'>
      <legend id={id} className='text-sm font-medium'>
        {t('Provider')}
      </legend>
      <RadioGroup
        aria-labelledby={id}
        value={props.value ?? ''}
        onValueChange={(value) => {
          const provider = KEY_PROVIDERS.find((item) => item === value)
          if (provider) props.onChange(provider)
        }}
        className='grid grid-cols-2 gap-2.5 sm:grid-cols-4'
      >
        {KEY_PROVIDERS.map((provider) => {
          const count = props.options.filter(
            (group) =>
              !group.hidden &&
              group.value !== 'auto' &&
              getKeyProvider(group.platform) === provider
          ).length
          return (
            <Label
              key={provider}
              htmlFor={`${id}-${provider}`}
              className={cn(
                'maple-press relative flex min-h-24 min-w-0 cursor-pointer flex-col justify-center gap-2 rounded-xl border px-2 py-4 text-center transition-colors hover:bg-muted/40 has-data-checked:border-foreground has-data-checked:bg-muted has-data-checked:ring-1 has-data-checked:ring-foreground',
                count === 0 && 'cursor-not-allowed opacity-40'
              )}
            >
              <RadioGroupItem
                id={`${id}-${provider}`}
                value={provider}
                disabled={count === 0}
                className='absolute top-2 right-2'
              />
              <span
                aria-hidden='true'
                className='flex h-8 items-center justify-center gap-1.5'
              >
                {KEY_PROVIDER_ICONS[provider].map((icon) => (
                  <span
                    key={icon}
                    className='bg-muted/60 flex size-8 items-center justify-center rounded-lg'
                  >
                    {getLobeIcon(icon, 24)}
                  </span>
                ))}
              </span>
              <span className='max-w-full truncate text-sm font-semibold'>
                {t(KEY_PROVIDER_LABELS[provider])}
              </span>
            </Label>
          )
        })}
      </RadioGroup>
    </fieldset>
  )
}
