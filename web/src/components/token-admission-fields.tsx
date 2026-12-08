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

import {
  FieldError,
  FieldGroup,
  FieldLegend,
  FieldSet,
} from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { getCurrencyLabel } from '@/lib/currency'
import { parseQuotaFromDollars, quotaUnitsToDollars } from '@/lib/format'
import type { TokenAdmissionPolicy } from '@/lib/token-admission'
import { useSystemConfigStore } from '@/stores/system-config-store'

type SpendingField = 'quota_5h' | 'quota_1d' | 'quota_7d'

// Updates only the edited field. Existing integer spending limits do not pass
// through display-currency conversion when another setting changes.
export function TokenAdmissionFields(props: {
  value: TokenAdmissionPolicy
  onChange: (value: TokenAdmissionPolicy) => void
  disabled?: boolean
  errors?: Partial<Record<keyof TokenAdmissionPolicy, string>>
  spendingDraft?: Record<SpendingField, number>
  onSpendingDraftChange?: (field: SpendingField, amount: number) => void
}) {
  const { t } = useTranslation()
  const id = useId()
  useSystemConfigStore((state) => state.config.currency)
  const currency = getCurrencyLabel()
  const validation = (field: keyof TokenAdmissionPolicy) => ({
    'aria-invalid': Boolean(props.errors?.[field]),
    'aria-describedby': props.errors?.[field]
      ? `${id}-${field}-error`
      : undefined,
  })
  const error = (field: keyof TokenAdmissionPolicy) => (
    <FieldError id={`${id}-${field}-error`}>{props.errors?.[field]}</FieldError>
  )
  const requestFields = [
    { name: 'concurrency_limit', label: 'Concurrent requests', max: 1000 },
    { name: 'queue_max_waiting', label: 'Queued requests', max: 1000 },
    {
      name: 'queue_timeout_seconds',
      label: 'Queue timeout (seconds)',
      max: 300,
    },
    { name: 'requests_per_minute', label: 'Requests per minute', max: 1000000 },
  ] as const
  const spendingFields = [
    { name: 'quota_5h', label: '5-hour spending limit ({{currency}})' },
    { name: 'quota_1d', label: '24-hour spending limit ({{currency}})' },
    { name: 'quota_7d', label: '7-day spending limit ({{currency}})' },
  ] as const
  return (
    <FieldGroup>
      <FieldSet disabled={props.disabled}>
        <FieldLegend variant='label'>{t('Request limits')}</FieldLegend>
        <p className='text-muted-foreground text-xs'>
          {t(
            'Zero disables each limit. Queuing requires a concurrency limit and a timeout.'
          )}
        </p>
        <FieldGroup className='grid gap-4 sm:grid-cols-2'>
          {requestFields.map((field) => (
            <div key={field.name} className='space-y-2'>
              <Label htmlFor={`${id}-${field.name}`}>{t(field.label)}</Label>
              <Input
                id={`${id}-${field.name}`}
                {...validation(field.name)}
                type='number'
                min={0}
                max={field.max}
                step={1}
                value={props.value[field.name]}
                onChange={(event) =>
                  props.onChange({
                    ...props.value,
                    [field.name]: Number(event.target.value),
                  })
                }
              />
              {error(field.name)}
            </div>
          ))}
        </FieldGroup>
      </FieldSet>
      <FieldSet disabled={props.disabled}>
        <FieldLegend variant='label'>
          {t('Rolling spending limits')}
        </FieldLegend>
        <p className='text-muted-foreground text-xs'>
          {t(
            'Limits use settled spending over rolling windows. In-flight requests may exceed a limit.'
          )}
        </p>
        <FieldGroup className='grid gap-4 sm:grid-cols-3'>
          {spendingFields.map((field) => (
            <div key={field.name} className='space-y-2'>
              <Label htmlFor={`${id}-${field.name}`}>
                {t(field.label, { currency })}
              </Label>
              <Input
                id={`${id}-${field.name}`}
                {...validation(field.name)}
                type='number'
                min={0}
                step='any'
                value={
                  props.spendingDraft?.[field.name] ??
                  quotaUnitsToDollars(props.value[field.name])
                }
                onChange={(event) => {
                  const amount = Number(event.target.value)
                  if (props.onSpendingDraftChange) {
                    props.onSpendingDraftChange(field.name, amount)
                  } else {
                    props.onChange({
                      ...props.value,
                      [field.name]: parseQuotaFromDollars(amount),
                    })
                  }
                }}
              />
              {error(field.name)}
            </div>
          ))}
        </FieldGroup>
      </FieldSet>
      <div className='space-y-2'>
        <Label htmlFor={`${id}-blacklist`}>{t('IP blacklist')}</Label>
        <Textarea
          id={`${id}-blacklist`}
          {...validation('ip_blacklist')}
          disabled={props.disabled}
          value={props.value.ip_blacklist}
          onChange={(event) =>
            props.onChange({ ...props.value, ip_blacklist: event.target.value })
          }
        />
        <p className='text-muted-foreground text-xs'>
          {t('One IP address or CIDR per line. Commas are also accepted.')}
        </p>
        {error('ip_blacklist')}
      </div>
      <div className='flex items-center justify-between gap-3'>
        <Label htmlFor={`${id}-datacenter`}>
          {t('Automatically block data center IPs')}
        </Label>
        <Switch
          id={`${id}-datacenter`}
          {...validation('auto_block_datacenter_ips')}
          disabled={props.disabled}
          checked={props.value.auto_block_datacenter_ips}
          onCheckedChange={(checked) =>
            props.onChange({
              ...props.value,
              auto_block_datacenter_ips: checked,
            })
          }
        />
      </div>
      {error('auto_block_datacenter_ips')}
    </FieldGroup>
  )
}
