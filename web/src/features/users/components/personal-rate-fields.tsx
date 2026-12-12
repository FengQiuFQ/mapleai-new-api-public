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
import { Plus, X } from 'lucide-react'
import { useFieldArray, useFormContext, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { SideDrawerSection } from '@/components/drawer-layout'
import { GroupMultiplierBadge } from '@/components/group-badge'
import { Button } from '@/components/ui/button'
import { Combobox } from '@/components/ui/combobox'
import {
  FormControl,
  FormField,
  FormItem,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'

import type { UserFormValues } from '../lib'
import type { PersonalPricing } from '../types'

export function PersonalRateFields(props: {
  pricing: PersonalPricing
  disabled: boolean
}) {
  const { t } = useTranslation()
  const { control, setValue, clearErrors } = useFormContext<UserFormValues>()
  const { fields, append, remove } = useFieldArray({
    control,
    name: 'personal_rates',
  })
  const rows = useWatch({ control, name: 'personal_rates' }) ?? []
  const selected = new Set(rows.map((row) => row.group))
  const groups = props.pricing.groups
  const options = groups
    .filter((g) => g.ratio > 0)
    .map((g) => ({
      value: g.group,
      label: g.label,
      description:
        g.label !== g.group &&
        groups.some(
          (other) => other.group !== g.group && other.label === g.label
        )
          ? g.group
          : undefined,
    }))
  const discounted = groups.filter(
    (group) => group.ratio < group.base && !selected.has(group.group)
  )
  return (
    <SideDrawerSection>
      <div className='flex items-center justify-between gap-2'>
        <h3 className='text-sm font-medium'>{t('Personal multipliers')}</h3>
        <Button
          type='button'
          variant='outline'
          size='sm'
          disabled={
            props.disabled ||
            selected.has('') ||
            !options.some((o) => !selected.has(o.value))
          }
          onClick={() => append({ group: '', ratio: '' })}
        >
          <Plus aria-hidden='true' />
          {t('Add group')}
        </Button>
      </div>
      {fields.length > 0 && (
        <div className='text-muted-foreground grid grid-cols-[minmax(0,1fr)_6rem_2rem] gap-2 text-xs'>
          <span>{t('Token group')}</span>
          <span>{t('Discounted multiplier')}</span>
        </div>
      )}
      {fields.map((field, index) => {
        const row = rows[index] ?? field
        const group = groups.find((g) => g.group === row.group)
        const price = Number(row.ratio)
        const effective =
          group && price > 0 ? Math.min(group.ratio, price) : group?.ratio
        return (
          <div
            key={field.id}
            className='grid min-w-0 grid-cols-[minmax(0,1fr)_6rem_auto] items-center gap-2'
          >
            <FormField
              control={control}
              name={`personal_rates.${index}.group`}
              render={({ field }) => (
                <FormItem className='min-w-0'>
                  <FormControl>
                    <Combobox
                      aria-label={t('Select a group')}
                      options={options.filter(
                        (o) => o.value === row.group || !selected.has(o.value)
                      )}
                      value={field.value}
                      placeholder={row.group || t('Select a group')}
                      disabled={props.disabled}
                      onValueChange={(value) => {
                        field.onChange(value ?? '')
                        setValue(`personal_rates.${index}.ratio`, '', {
                          shouldDirty: true,
                        })
                        clearErrors('personal_rates')
                      }}
                    />
                  </FormControl>
                  <FormMessage role='alert' />
                </FormItem>
              )}
            />
            <FormField
              control={control}
              name={`personal_rates.${index}.ratio`}
              render={({ field }) => (
                <FormItem className='min-w-0'>
                  <FormControl>
                    <Input
                      {...field}
                      onChange={(event) => {
                        field.onChange(event)
                        clearErrors('personal_rates')
                      }}
                      type='number'
                      inputMode='decimal'
                      step='any'
                      aria-label={t('Discounted multiplier')}
                      placeholder={group ? `${group.ratio}x` : '0.00'}
                      disabled={props.disabled || !group || group.ratio <= 0}
                      className='tabular-nums'
                    />
                  </FormControl>
                  <FormMessage role='alert' className='wrap-anywhere' />
                </FormItem>
              )}
            />
            <Button
              type='button'
              variant='ghost'
              size='icon-sm'
              aria-label={t('Remove group')}
              title={t('Remove group')}
              disabled={props.disabled}
              onClick={() => {
                remove(index)
                clearErrors('personal_rates')
              }}
            >
              <X aria-hidden='true' />
            </Button>
            {row.group && (
              <div className='text-muted-foreground col-span-full flex min-w-0 items-center justify-between gap-2 text-xs'>
                <span
                  className='min-w-0 truncate'
                  title={group?.label ?? row.group}
                >
                  {group
                    ? `${t('Group rate multiplier')}: ${group.ratio}x`
                    : t('Unavailable')}
                </span>
                {group && (
                  <GroupMultiplierBadge
                    ratio={effective}
                    originalRatio={group.base}
                  />
                )}
              </div>
            )}
          </div>
        )
      })}
      {discounted.length > 0 && (
        <div className='space-y-2'>
          <h4 className='text-muted-foreground text-xs'>
            {t('User group discounts')}
          </h4>
          {discounted.map((g) => (
            <div
              key={g.group}
              className='flex min-w-0 items-center justify-between gap-2 text-sm'
            >
              <span className='min-w-0 truncate' title={g.label}>
                {g.label}
              </span>
              <GroupMultiplierBadge ratio={g.ratio} originalRatio={g.base} />
            </div>
          ))}
        </div>
      )}
    </SideDrawerSection>
  )
}
