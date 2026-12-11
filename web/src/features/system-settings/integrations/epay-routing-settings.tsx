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
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Textarea } from '@/components/ui/textarea'
import { handleServerError } from '@/lib/handle-server-error'
import { requireServerSuccess } from '@/lib/server-error-message'

import { updateSystemOption } from '../api'
import {
  SettingsForm,
  SettingsFormGrid,
  SettingsSwitchField,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import type { BillingSettings } from '../types'
import {
  EpayMethodRoutingFields,
  type EpayMethodRoute,
} from './epay-method-routing-fields'

const routingDefaults = {
  mode: 'primary',
  secondary_weight: 50,
  secondary_methods: ['alipay', 'wxpay'],
  custom_amount_enabled: true,
  custom_amount_min: 1,
  custom_amount_max: 10,
  custom_route_threshold: 10,
  custom_route_gateway: 'secondary',
  method_routes: {} as Record<string, EpayMethodRoute>,
}
type Routing = typeof routingDefaults

const credentials = [
  ['payment_setting.epay_secondary_address', 'Epay endpoint'],
  ['payment_setting.epay_secondary_id', 'Epay merchant ID'],
  ['payment_setting.epay_secondary_private_key', 'Merchant RSA private key'],
  ['payment_setting.epay_secondary_public_key', 'Platform RSA public key'],
] as const

function initialRouting(
  settings: Pick<BillingSettings, 'payment_setting.epay_routing'>
): Routing {
  try {
    return {
      ...routingDefaults,
      ...JSON.parse(settings['payment_setting.epay_routing'] || '{}'),
    }
  } catch {
    return { ...routingDefaults }
  }
}

export function EpayRoutingSettings(props: {
  settings: Pick<
    BillingSettings,
    (typeof credentials)[number][0] | 'payment_setting.epay_routing'
  >
}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const routingModes = [
    { value: 'primary', label: t('Primary gateway only') },
    { value: 'secondary', label: t('Secondary gateway only') },
    { value: 'split', label: t('Split between gateways') },
  ]
  const customRoutes = [
    { value: 'normal', label: t('Follow normal routing') },
    { value: 'primary', label: t('Primary gateway') },
    { value: 'secondary', label: t('Secondary gateway') },
  ]
  const formRef = useRef<HTMLFormElement>(null)
  const [routing, setRouting] = useState(() => initialRouting(props.settings))
  const [gateway, setGateway] = useState(() =>
    Object.fromEntries(
      credentials.map(([key]) => [key, props.settings[key] || ''])
    )
  )
  const signature = JSON.stringify({
    routing: initialRouting(props.settings),
    gateway: Object.fromEntries(
      credentials.map(([key]) => [key, props.settings[key] || ''])
    ),
  })
  useEffect(() => {
    const saved = JSON.parse(signature) as {
      routing: Routing
      gateway: Record<string, string>
    }
    setRouting(saved.routing)
    setGateway(saved.gateway)
  }, [signature]) // Only refresh when these saved settings change.

  const save = useMutation({
    mutationFn: async () => {
      // Keep an omitted private key. Save credentials before enabling routing.
      for (const [key] of credentials) {
        const value = gateway[key].trim()
        if (key.endsWith('private_key') && !value) continue
        if (value !== (props.settings[key] || '')) {
          requireServerSuccess(await updateSystemOption({ key, value }))
        }
      }
      requireServerSuccess(
        await updateSystemOption({
          key: 'payment_setting.epay_routing',
          value: JSON.stringify(routing),
        })
      )
    },
    onSuccess: () => {
      setGateway((value) => ({
        ...value,
        'payment_setting.epay_secondary_private_key': '',
      }))
      void queryClient.invalidateQueries({ queryKey: ['system-options'] })
      void queryClient.invalidateQueries({ queryKey: ['topup-info'] })
      toast.success(t('Setting updated successfully'))
    },
    onError: (error) => handleServerError(error, t('Failed to update setting')),
  })
  const setNumber = (
    key:
      | 'secondary_weight'
      | 'custom_amount_min'
      | 'custom_amount_max'
      | 'custom_route_threshold',
    value: string
  ) => setRouting((current) => ({ ...current, [key]: Number(value) }))

  return (
    <SettingsSection title={t('Payment routing')}>
      <SettingsForm
        ref={formRef}
        onSubmit={(event) => {
          event.preventDefault()
          save.mutate()
        }}
      >
        <fieldset disabled={save.isPending} className='min-w-0 space-y-6'>
          <p className='text-muted-foreground text-sm'>
            {t('Existing orders keep their original gateway.')}
          </p>
          <div className='space-y-2'>
            <Label htmlFor='epay-routing-mode'>{t('Payment routing')}</Label>
            <Select
              items={routingModes}
              value={routing.mode}
              onValueChange={(value) =>
                value && setRouting((current) => ({ ...current, mode: value }))
              }
            >
              <SelectTrigger id='epay-routing-mode' className='w-full'>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {routingModes.map((item) => (
                  <SelectItem key={item.value} value={item.value}>
                    {item.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          {routing.mode === 'split' && (
            <SettingsFormGrid>
              <div className='space-y-2'>
                <Label htmlFor='epay-share'>
                  {t('Secondary gateway share (%)')}
                </Label>
                <Input
                  id='epay-share'
                  type='number'
                  min={0}
                  max={100}
                  step={1}
                  required
                  value={routing.secondary_weight}
                  onChange={(event) =>
                    setNumber('secondary_weight', event.target.value)
                  }
                />
              </div>
              <div className='space-y-2'>
                <Label htmlFor='epay-custom-gateway'>
                  {t('Custom amount gateway')}
                </Label>
                <Select
                  items={customRoutes}
                  value={routing.custom_route_gateway || 'normal'}
                  onValueChange={(value) =>
                    value &&
                    setRouting((current) => ({
                      ...current,
                      custom_route_gateway: value === 'normal' ? '' : value,
                    }))
                  }
                >
                  <SelectTrigger id='epay-custom-gateway' className='w-full'>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {customRoutes.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              {routing.custom_route_gateway && (
                <div className='space-y-2'>
                  <Label htmlFor='epay-threshold'>
                    {t('Route custom amounts above')}
                  </Label>
                  <Input
                    id='epay-threshold'
                    type='number'
                    min={0}
                    step={1}
                    required
                    value={routing.custom_route_threshold}
                    onChange={(event) =>
                      setNumber('custom_route_threshold', event.target.value)
                    }
                  />
                </div>
              )}
            </SettingsFormGrid>
          )}
          <EpayMethodRoutingFields
            value={routing.method_routes || {}}
            onChange={(value) =>
              setRouting((current) => ({ ...current, method_routes: value }))
            }
          />
          <SettingsSwitchField
            controlId='epay-custom-enabled'
            label={t('Custom top-up amounts')}
            checked={routing.custom_amount_enabled}
            onCheckedChange={(checked) =>
              setRouting((current) => ({
                ...current,
                custom_amount_enabled: checked,
              }))
            }
          />
          {routing.custom_amount_enabled && (
            <SettingsFormGrid>
              <div className='space-y-2'>
                <Label htmlFor='epay-custom-min'>
                  {t('Custom amount minimum')}
                </Label>
                <Input
                  id='epay-custom-min'
                  type='number'
                  min={1}
                  max={routing.custom_amount_max}
                  step={1}
                  required
                  value={routing.custom_amount_min}
                  onChange={(event) =>
                    setNumber('custom_amount_min', event.target.value)
                  }
                />
              </div>
              <div className='space-y-2'>
                <Label htmlFor='epay-custom-max'>
                  {t('Custom amount maximum')}
                </Label>
                <Input
                  id='epay-custom-max'
                  type='number'
                  min={routing.custom_amount_min}
                  step={1}
                  required
                  value={routing.custom_amount_max}
                  onChange={(event) =>
                    setNumber('custom_amount_max', event.target.value)
                  }
                />
              </div>
            </SettingsFormGrid>
          )}
          <div className='space-y-4 rounded-xl border p-4'>
            <h4 className='text-sm font-semibold'>{t('Secondary gateway')}</h4>
            <SettingsFormGrid>
              {credentials.map(([key, label]) => (
                <div key={key} className='min-w-0 space-y-2'>
                  <Label htmlFor={key}>{t(label)}</Label>
                  {key.endsWith('_key') ? (
                    <Textarea
                      id={key}
                      autoComplete='off'
                      spellCheck={false}
                      className='font-mono text-xs'
                      rows={4}
                      value={gateway[key]}
                      placeholder={
                        key.endsWith('private_key')
                          ? t('Leave blank to keep existing')
                          : undefined
                      }
                      onChange={(event) =>
                        setGateway((current) => ({
                          ...current,
                          [key]: event.target.value,
                        }))
                      }
                    />
                  ) : (
                    <Input
                      id={key}
                      value={gateway[key]}
                      autoComplete='off'
                      onChange={(event) =>
                        setGateway((current) => ({
                          ...current,
                          [key]: event.target.value,
                        }))
                      }
                    />
                  )}
                </div>
              ))}
            </SettingsFormGrid>
            <div>
              <p className='mb-2 text-sm font-medium'>
                {t('Secondary payment methods')}
              </p>
              {(['alipay', 'wxpay', 'usdt'] as const).map((method) => (
                <SettingsSwitchField
                  key={method}
                  controlId={`secondary-${method}`}
                  label={t(
                    (
                      {
                        alipay: 'Alipay',
                        wxpay: 'WeChat Pay',
                        usdt: 'USDT',
                      } as const
                    )[method]
                  )}
                  checked={routing.secondary_methods.includes(method)}
                  onCheckedChange={(checked) =>
                    setRouting((current) => ({
                      ...current,
                      secondary_methods: checked
                        ? [...current.secondary_methods, method]
                        : current.secondary_methods.filter(
                            (value) => value !== method
                          ),
                    }))
                  }
                />
              ))}
            </div>
          </div>
        </fieldset>
        <SettingsPageFormActions
          onSave={() => formRef.current?.requestSubmit()}
          isSaving={save.isPending}
        />
      </SettingsForm>
    </SettingsSection>
  )
}
