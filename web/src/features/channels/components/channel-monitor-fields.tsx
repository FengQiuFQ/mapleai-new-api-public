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
} from '@/components/ui/form'
import { Switch } from '@/components/ui/switch'

import type { ChannelFormValues } from '../lib/channel-form'
import { getChannelIdentificationModel } from '../lib/channel-monitor'

export function ChannelMonitorFields(props: { disabled: boolean }) {
  const { t } = useTranslation()
  const form = useFormContext<ChannelFormValues>()
  const [testModel, models] = form.watch(['test_model', 'models'])
  const identificationModel = getChannelIdentificationModel({
    test_model: testModel,
    models,
  })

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
                  'Check this channel every 60 seconds for availability and first token time.'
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
                <FormLabel>{t('Hourly model identification')}</FormLabel>
                <FormDescription>
                  {t(
                    'Identify the GPT model every hour using numeric fingerprints. Detection model: {{model}}',
                    { model: identificationModel }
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
      <p className='text-muted-foreground text-xs'>
        {t(
          'Global channel health switches also apply. Manage public visibility in group display settings.'
        )}
      </p>
    </fieldset>
  )
}
