import { zodResolver } from '@hookform/resolvers/zod'
import type { TFunction } from 'i18next'
import { CircleCheck, KeyRound } from 'lucide-react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { z } from 'zod'

import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Textarea } from '@/components/ui/textarea'
import {
  getEditableQuotaStep,
  parseQuotaFromDollars,
  quotaUnitsToEditableAmount,
} from '@/lib/format'

import type { Team } from './api'

function getSettingsSchema(t: TFunction) {
  return z.object({
    name: z.string().trim().min(1, t('Please enter a name')).max(100),
    description: z.string().max(2000),
    max_members: z.number().int().min(1).max(10000),
    max_keys: z.number().int().min(1).max(10000),
    daily_limit: z.number().int().min(0).max(Number.MAX_SAFE_INTEGER),
    monthly_limit: z.number().int().min(0).max(Number.MAX_SAFE_INTEGER),
    allow_member_keys: z.boolean(),
    status: z.enum(['active', 'disabled']),
  })
}

export type TeamSettingsValues = z.infer<ReturnType<typeof getSettingsSchema>>

export function TeamSettingsForm(props: {
  team?: Team
  pending: boolean
  onSubmit: (values: TeamSettingsValues) => void
}) {
  const { t } = useTranslation()
  const form = useForm<TeamSettingsValues>({
    resolver: zodResolver(getSettingsSchema(t)),
    defaultValues: {
      name: props.team?.name ?? '',
      description: props.team?.description ?? '',
      max_members: props.team?.max_members ?? 20,
      max_keys: props.team?.max_keys ?? 50,
      daily_limit: props.team?.daily_limit ?? 0,
      monthly_limit: props.team?.monthly_limit ?? 0,
      allow_member_keys: props.team?.allow_member_keys ?? true,
      status: props.team?.status === 'disabled' ? 'disabled' : 'active',
    },
  })
  return (
    <Form {...form}>
      <form className='space-y-4' onSubmit={form.handleSubmit(props.onSubmit)}>
        <FormField
          control={form.control}
          name='name'
          render={({ field }) => (
            <FormItem>
              <FormLabel>{t(props.team ? 'Team name' : 'Name')}</FormLabel>
              <FormControl>
                <Input {...field} maxLength={100} />
              </FormControl>
              <FormMessage />
            </FormItem>
          )}
        />
        <FormField
          control={form.control}
          name='description'
          render={({ field }) => (
            <FormItem>
              <FormLabel>{t('Description')}</FormLabel>
              <FormControl>
                <Textarea {...field} maxLength={2000} />
              </FormControl>
              <FormMessage />
            </FormItem>
          )}
        />
        <div className='grid gap-3 sm:grid-cols-2'>
          {(
            [
              {
                name: 'max_members',
                label: t('Member limit'),
                min: 1,
                max: 10000,
              },
              {
                name: 'max_keys',
                label: t('API key limit'),
                min: 1,
                max: 10000,
              },
              {
                name: 'daily_limit',
                label: t('Daily quota budget'),
                min: 0,
                max: Number.MAX_SAFE_INTEGER,
              },
              {
                name: 'monthly_limit',
                label: t('Monthly quota budget'),
                min: 0,
                max: Number.MAX_SAFE_INTEGER,
              },
            ] as const
          )
            .filter(
              (setting) =>
                props.team ||
                !['daily_limit', 'monthly_limit'].includes(setting.name)
            )
            .map((setting) => (
              <FormField
                key={setting.name}
                control={form.control}
                name={setting.name}
                render={({ field }) => {
                  const budget =
                    setting.name === 'daily_limit' ||
                    setting.name === 'monthly_limit'
                  let inputValue: number | string = field.value
                  if (Number.isNaN(field.value)) inputValue = ''
                  else if (budget) {
                    inputValue = quotaUnitsToEditableAmount(field.value)
                  }
                  return (
                    <FormItem>
                      <FormLabel>{setting.label}</FormLabel>
                      <FormControl>
                        <Input
                          {...field}
                          type='number'
                          min={setting.min}
                          max={setting.max}
                          step={budget ? getEditableQuotaStep() : 1}
                          value={inputValue}
                          onChange={(event) => {
                            if (event.target.value === '') {
                              field.onChange(Number.NaN)
                            } else {
                              field.onChange(
                                budget
                                  ? parseQuotaFromDollars(
                                      event.target.valueAsNumber
                                    )
                                  : event.target.valueAsNumber
                              )
                            }
                          }}
                        />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )
                }}
              />
            ))}
          <FormField
            control={form.control}
            name='allow_member_keys'
            render={({ field }) => (
              <FormItem>
                <FormLabel>
                  <KeyRound className='size-4' aria-hidden='true' />
                  {t('Members can create API keys')}
                </FormLabel>
                <FormControl>
                  <NativeSelect
                    value={field.value ? 'enabled' : 'disabled'}
                    onChange={(event) =>
                      field.onChange(event.target.value === 'enabled')
                    }
                  >
                    <NativeSelectOption value='enabled'>
                      {t('Enabled')}
                    </NativeSelectOption>
                    <NativeSelectOption value='disabled'>
                      {t('Disabled')}
                    </NativeSelectOption>
                  </NativeSelect>
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          {props.team && (
            <FormField
              control={form.control}
              name='status'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>
                    <CircleCheck className='size-4' aria-hidden='true' />
                    {t('Team status')}
                  </FormLabel>
                  <FormControl>
                    <NativeSelect {...field}>
                      <NativeSelectOption value='active'>
                        {t('Active')}
                      </NativeSelectOption>
                      <NativeSelectOption value='disabled'>
                        {t('Disabled')}
                      </NativeSelectOption>
                    </NativeSelect>
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
          )}
        </div>
        <Button
          type='submit'
          variant={props.team ? 'outline' : 'default'}
          disabled={props.pending}
        >
          {t(props.team ? 'Save changes' : 'Create team')}
        </Button>
      </form>
    </Form>
  )
}
