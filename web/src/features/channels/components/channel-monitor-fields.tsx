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
import { useEffect } from 'react'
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

import { useChannelGroupCatalog } from '../hooks/use-channel-group-catalog'
import type { ChannelFormValues } from '../lib/channel-form'
import { getChannelIdentificationModel } from '../lib/channel-monitor'

export function ChannelMonitorFields(props: { disabled: boolean }) {
  const { t } = useTranslation()
  const form = useFormContext<ChannelFormValues>()
  const [models, group, identificationEnabled, identificationInterval] =
    form.watch([
      'models',
      'group',
      'model_detection_enabled',
      'model_detection_interval_minutes',
    ])
  const catalog = useChannelGroupCatalog()
  const identificationModel = getChannelIdentificationModel(
    { models, group },
    catalog.data?.data.groups
  )

  useEffect(() => {
    if (
      props.disabled ||
      (identificationModel && identificationEnabled !== false) ||
      identificationInterval === undefined
    ) {
      return
    }
    if (
      !Number.isInteger(identificationInterval) ||
      identificationInterval < 1 ||
      identificationInterval > 1440
    ) {
      form.setValue('model_detection_interval_minutes', 120, {
        shouldValidate: true,
      })
    }
  }, [
    form,
    identificationEnabled,
    identificationInterval,
    identificationModel,
    props.disabled,
  ])

  return (
    <fieldset
      disabled={props.disabled}
      aria-label={t('Channel monitoring')}
      className='border-border/60 min-w-0 space-y-4 rounded-lg border p-4 disabled:opacity-60'
    >
      <legend className='px-1 text-sm font-medium'>
        {t('Channel monitoring')}
      </legend>
      <FormField
        control={form.control}
        name='availability_probe_enabled'
        render={({ field }) => (
          <FormItem className='flex items-center justify-between gap-4'>
            <div className='space-y-1'>
              <FormLabel>{t('Active service monitoring')}</FormLabel>
              <FormDescription>
                {t(
                  'Use recent requests to measure availability and first token time; probe idle channels at the configured interval.'
                )}
              </FormDescription>
            </div>
            <FormControl>
              <Switch
                disabled={props.disabled}
                checked={field.value !== false}
                onCheckedChange={field.onChange}
              />
            </FormControl>
          </FormItem>
        )}
      />
      {identificationModel && (
        <FormField
          control={form.control}
          name='model_detection_enabled'
          render={({ field }) => (
            <FormItem className='flex items-center justify-between gap-4'>
              <div className='min-w-0 space-y-1'>
                <FormLabel>{t('Model identification')}</FormLabel>
                <FormDescription>
                  {t(
                    'Randomly check a configured GPT 6.1 Sol, 6.2 Sol, 6.1 Astra or 6.2 Astra model at each interval.'
                  )}{' '}
                  {t(
                    'Stop at the first valid sample. Retry empty checks up to three times and mismatches up to twice; prefer a matching result.'
                  )}
                </FormDescription>
              </div>
              <FormControl>
                <Switch
                  disabled={props.disabled}
                  checked={field.value !== false}
                  onCheckedChange={field.onChange}
                />
              </FormControl>
            </FormItem>
          )}
        />
      )}
      {identificationModel && (
        <FormField
          control={form.control}
          name='model_detection_interval_minutes'
          render={({ field }) => (
            <FormItem>
              <FormLabel>
                {t('Model identification interval (minutes)')}
              </FormLabel>
              <FormControl>
                <Input
                  {...field}
                  type='number'
                  min={1}
                  max={1440}
                  step={1}
                  value={field.value ?? 120}
                  disabled={props.disabled || identificationEnabled === false}
                  onChange={(event) =>
                    field.onChange(
                      event.target.value === ''
                        ? undefined
                        : Number(event.target.value)
                    )
                  }
                />
              </FormControl>
              <FormDescription>
                {t(
                  'Default: 120 minutes. Checks align to the interval boundary (UTC+8).'
                )}
              </FormDescription>
              <FormMessage />
            </FormItem>
          )}
        />
      )}
      {!identificationModel && (
        <p className='text-muted-foreground text-xs'>
          {t(
            'Model identification requires a GPT category and a configured GPT 6.1/6.2 Sol or Astra model.'
          )}
        </p>
      )}
      <p className='text-muted-foreground text-xs'>
        {t(
          'Global channel health switches also apply. Manage public visibility in group display settings.'
        )}
      </p>
    </fieldset>
  )
}
