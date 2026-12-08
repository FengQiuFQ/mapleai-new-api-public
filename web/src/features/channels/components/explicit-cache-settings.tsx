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
import { useFormContext } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'

import { CHANNEL_TYPE_NEW_API, CHANNEL_TYPE_SUB2API } from '../constants'
import type { ChannelFormValues } from '../lib/channel-form'

export function ExplicitCacheSettings(props: {
  channelType: number
  disabled?: boolean
}) {
  const { t } = useTranslation()
  const form = useFormContext<ChannelFormValues>()
  if (
    ![24, CHANNEL_TYPE_NEW_API, CHANNEL_TYPE_SUB2API].includes(
      props.channelType
    )
  ) {
    return null
  }

  return (
    <div className='space-y-3 px-4 py-3'>
      <FormField
        control={form.control}
        name='explicit_cache_upstream'
        render={({ field }) => (
          <FormItem className='flex items-center justify-between gap-4'>
            <div className='space-y-0.5'>
              <FormLabel>
                {t('Upstream supports Gemini explicit caching')}
              </FormLabel>
              <FormDescription>
                {t(
                  'Official Gemini supports caching automatically. Enable this declaration for a compatible relay only after confirming its support. Cached content remains bound to this channel and credential.'
                )}
              </FormDescription>
            </div>
            <FormControl>
              <Switch
                checked={field.value === true}
                onCheckedChange={field.onChange}
                onBlur={field.onBlur}
                name={field.name}
                ref={field.ref}
                disabled={props.disabled}
              />
            </FormControl>
          </FormItem>
        )}
      />
      <FormField
        control={form.control}
        name='explicit_cache_upstream_max_ttl_seconds'
        render={({ field }) => (
          <FormItem>
            <FormLabel>{t('Maximum cache lifetime (seconds)')}</FormLabel>
            <FormControl>
              <Input
                type='number'
                min={0}
                max={86400}
                step={1}
                value={field.value ?? 0}
                onChange={(event) =>
                  field.onChange(
                    event.target.value === '' ? 0 : Number(event.target.value)
                  )
                }
                onBlur={field.onBlur}
                name={field.name}
                ref={field.ref}
                disabled={props.disabled}
              />
            </FormControl>
            <FormDescription>
              {t(
                'Use 0 for the platform limit of 24 hours, or set 1–86400 seconds. This limit does not enable an unsupported upstream.'
              )}
            </FormDescription>
            <FormMessage />
          </FormItem>
        )}
      />
    </div>
  )
}
