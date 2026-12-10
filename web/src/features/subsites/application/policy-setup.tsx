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
import type { Control } from 'react-hook-form'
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
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Switch } from '@/components/ui/switch'

import type { SubsiteOpeningPolicyValues } from './policy'
import type { SubsiteApplicationPolicy } from './types'

export function OpeningSetupFields(props: {
  control: Control<SubsiteOpeningPolicyValues>
  policy: SubsiteApplicationPolicy
  busy: boolean
}) {
  const { t } = useTranslation()
  return (
    <section
      className='flex flex-col gap-5'
      aria-label={t('Automatic opening setup')}
    >
      <div className='flex flex-col gap-1'>
        <h3 className='font-medium'>{t('Automatic opening setup')}</h3>
        <p className='text-muted-foreground text-sm'>
          {t(
            'After approval, prepare the domain and groups before sending the opening email. Existing subsite settings are preserved.'
          )}
        </p>
      </div>
      {props.policy.auto_provision_enabled !== undefined && (
        <FormField
          control={props.control}
          name='auto_provision_enabled'
          render={({ field }) => (
            <FormItem className='flex items-center justify-between gap-4 rounded-lg border p-4'>
              <div className='flex flex-col gap-1'>
                <FormLabel>
                  {t('Prepare approved subsites automatically')}
                </FormLabel>
                <FormDescription>
                  {t(
                    'An assigned domain becomes public only after DNS and HTTPS verification succeed.'
                  )}
                </FormDescription>
              </div>
              <FormControl>
                <Switch
                  checked={field.value}
                  onCheckedChange={field.onChange}
                  disabled={props.busy}
                />
              </FormControl>
            </FormItem>
          )}
        />
      )}
      {props.policy.managed_domain_suffix && (
        <div className='flex flex-col gap-2'>
          <Label htmlFor='subsite-managed-suffix'>
            {t('Managed subdomain suffix')}
          </Label>
          <Input
            id='subsite-managed-suffix'
            value={props.policy.managed_domain_suffix}
            readOnly
          />
          <p className='text-muted-foreground text-sm'>
            {t(
              'The platform assigns a unique subdomain. External custom domains are outside this opening flow.'
            )}
          </p>
        </div>
      )}
      {props.policy.default_group_auto_sync_rule && (
        <div className='grid gap-4 sm:grid-cols-2'>
          <FormField
            control={props.control}
            name='group_sync_enabled'
            render={({ field }) => (
              <FormItem className='flex items-center justify-between gap-4 rounded-lg border p-4 sm:col-span-2'>
                <div className='flex flex-col gap-1'>
                  <FormLabel>
                    {t('Synchronize new distribution groups')}
                  </FormLabel>
                  <FormDescription>
                    {t(
                      'Enabled distribution groups are initialized on approval. This rule controls later additions without replacing manual prices.'
                    )}
                  </FormDescription>
                </div>
                <FormControl>
                  <Switch
                    checked={field.value}
                    onCheckedChange={field.onChange}
                    disabled={props.busy}
                  />
                </FormControl>
              </FormItem>
            )}
          />
          <FormField
            control={props.control}
            name='group_visibility'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('New group visibility')}</FormLabel>
                <FormControl>
                  <NativeSelect
                    {...field}
                    disabled={props.busy}
                    className='w-full'
                  >
                    <NativeSelectOption value='show'>
                      {t('Show')}
                    </NativeSelectOption>
                    <NativeSelectOption value='hide'>
                      {t('Hide')}
                    </NativeSelectOption>
                  </NativeSelect>
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={props.control}
            name='group_pricing_mode'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Pricing rule')}</FormLabel>
                <FormControl>
                  <NativeSelect
                    {...field}
                    disabled={props.busy}
                    className='w-full'
                  >
                    <NativeSelectOption value='floor'>
                      {t('Wholesale floor')}
                    </NativeSelectOption>
                    <NativeSelectOption value='percent'>
                      {t('Wholesale plus percent')}
                    </NativeSelectOption>
                    <NativeSelectOption value='fixed_delta'>
                      {t('Wholesale plus fixed multiplier')}
                    </NativeSelectOption>
                  </NativeSelect>
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={props.control}
            name='group_pricing_value'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Pricing value')}</FormLabel>
                <FormControl>
                  <Input
                    {...field}
                    type='number'
                    min='0'
                    step='any'
                    disabled={props.busy}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
        </div>
      )}
      {props.policy.opening_email_enabled !== undefined && (
        <FormField
          control={props.control}
          name='opening_email_enabled'
          render={({ field }) => (
            <FormItem className='flex items-center justify-between gap-4 rounded-lg border p-4'>
              <div className='flex flex-col gap-1'>
                <FormLabel>{t('Send opening email')}</FormLabel>
                <FormDescription>
                  {t(
                    'Notify the owner when the website is ready. Delivery failures remain visible and can be retried.'
                  )}
                </FormDescription>
              </div>
              <FormControl>
                <Switch
                  checked={field.value}
                  onCheckedChange={field.onChange}
                  disabled={props.busy}
                />
              </FormControl>
            </FormItem>
          )}
        />
      )}
    </section>
  )
}
