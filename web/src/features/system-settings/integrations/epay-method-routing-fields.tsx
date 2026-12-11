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
import { useTranslation } from 'react-i18next'

import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'

import { SettingsFormGrid } from '../components/settings-form-layout'

export interface EpayMethodRoute {
  mode: string
  large_amount_threshold: number
  large_amount_gateway: string
}

const defaultRoute: EpayMethodRoute = {
  mode: '',
  large_amount_threshold: 0,
  large_amount_gateway: '',
}

export function EpayMethodRoutingFields(props: {
  value: Record<string, EpayMethodRoute>
  onChange: (value: Record<string, EpayMethodRoute>) => void
}) {
  const { t } = useTranslation()
  const modes = [
    { value: 'normal', label: t('Follow normal routing') },
    { value: 'primary', label: t('Primary gateway only') },
    { value: 'secondary', label: t('Secondary gateway only') },
    { value: 'split', label: t('Split between gateways') },
  ]
  const largeRoutes = [
    { value: 'normal', label: t('Follow normal routing') },
    { value: 'primary', label: t('Primary gateway') },
    { value: 'secondary', label: t('Secondary gateway') },
  ]
  const update = (method: string, route: EpayMethodRoute) =>
    props.onChange({ ...props.value, [method]: route })

  return (
    <section className='space-y-4'>
      <div className='space-y-1'>
        <h4 className='text-sm font-semibold'>{t('Payment method routing')}</h4>
        <p className='text-muted-foreground text-sm'>
          {t('Rules use the actual payment amount in CNY.')}
        </p>
      </div>
      {[
        ['alipay', 'Alipay'],
        ['wxpay', 'WeChat Pay'],
        ['usdt', 'USDT'],
      ].map(([method, label]) => {
        const route = props.value[method] || defaultRoute
        const name = t(label)
        return (
          <div key={method} className='space-y-3 rounded-xl border p-4'>
            <h5 className='text-sm font-medium'>{name}</h5>
            <SettingsFormGrid>
              <div className='space-y-2'>
                <Label htmlFor={`epay-${method}-mode`}>
                  {t('{{method}} gateway', { method: name })}
                </Label>
                <Select
                  items={modes}
                  value={route.mode || 'normal'}
                  onValueChange={(value) =>
                    value &&
                    update(method, {
                      ...route,
                      mode: value === 'normal' ? '' : value,
                    })
                  }
                >
                  <SelectTrigger id={`epay-${method}-mode`} className='w-full'>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {modes.map((item) => (
                        <SelectItem key={item.value} value={item.value}>
                          {item.label}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </div>
              <div className='space-y-2'>
                <Label htmlFor={`epay-${method}-large-gateway`}>
                  {t('{{method}} large payment gateway', { method: name })}
                </Label>
                <Select
                  items={largeRoutes}
                  value={route.large_amount_gateway || 'normal'}
                  onValueChange={(value) =>
                    value &&
                    update(method, {
                      ...route,
                      large_amount_gateway: value === 'normal' ? '' : value,
                    })
                  }
                >
                  <SelectTrigger
                    id={`epay-${method}-large-gateway`}
                    className='w-full'
                  >
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {largeRoutes.map((item) => (
                        <SelectItem key={item.value} value={item.value}>
                          {item.label}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </div>
              {route.large_amount_gateway && (
                <div className='space-y-2'>
                  <Label htmlFor={`epay-${method}-large-threshold`}>
                    {t('{{method}} large payment threshold (CNY)', {
                      method: name,
                    })}
                  </Label>
                  <Input
                    id={`epay-${method}-large-threshold`}
                    type='number'
                    min={0}
                    step={1}
                    required
                    value={route.large_amount_threshold}
                    onChange={(event) =>
                      update(method, {
                        ...route,
                        large_amount_threshold: Number(event.target.value),
                      })
                    }
                  />
                  <p className='text-muted-foreground text-xs'>
                    {t(
                      'Amounts above this threshold use the selected gateway, including preset amounts.'
                    )}
                  </p>
                </div>
              )}
            </SettingsFormGrid>
          </div>
        )
      })}
    </section>
  )
}
