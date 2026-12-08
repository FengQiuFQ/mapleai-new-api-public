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
import { ArrowLeft } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { GROUP_PLATFORMS, GROUP_PLATFORM_INFO } from '@/lib/group-provider'

import type { ChannelGroupDisplay } from '../lib/channel-groups'

export function GroupCatalogEditor(props: {
  row: ChannelGroupDisplay
  disabled: boolean
  onBack: () => void
  onChange: (patch: Partial<ChannelGroupDisplay>) => void
}) {
  const { t } = useTranslation()
  return (
    <div className='space-y-4'>
      <Button type='button' variant='ghost' size='sm' onClick={props.onBack}>
        <ArrowLeft aria-hidden='true' />
        {t('Back to channels')}
      </Button>
      <fieldset
        disabled={props.disabled}
        className='min-w-0 space-y-4 rounded-xl border p-4'
      >
        <legend className='max-w-full truncate px-1 text-sm font-medium'>
          {props.row.label}
        </legend>
        <p className='text-muted-foreground text-xs break-all'>
          {t('Routing group')}: {props.row.value}
          {!props.row.selectable && ` · ${t('Not user selectable')}`}
        </p>
        <div className='grid gap-4 sm:grid-cols-2'>
          <div className='space-y-2'>
            <Label htmlFor='catalog-category'>{t('Provider category')}</Label>
            <NativeSelect
              id='catalog-category'
              value={props.row.platform}
              onChange={(event) =>
                props.onChange({ platform: event.target.value })
              }
              className='w-full'
            >
              {GROUP_PLATFORMS.map((platform) => (
                <NativeSelectOption key={platform} value={platform}>
                  {t(GROUP_PLATFORM_INFO[platform].label)}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          </div>
          <div className='space-y-2'>
            <Label htmlFor='catalog-label'>{t('Display name')}</Label>
            <Input
              id='catalog-label'
              maxLength={80}
              value={props.row.label}
              onChange={(event) =>
                props.onChange({ label: event.target.value })
              }
            />
          </div>
          <div className='space-y-2'>
            <Label htmlFor='catalog-order'>{t('Display order')}</Label>
            <Input
              id='catalog-order'
              type='number'
              min={0}
              max={100000}
              step={1}
              value={Number.isFinite(props.row.order) ? props.row.order : ''}
              onChange={(event) =>
                props.onChange({
                  order:
                    event.target.value === ''
                      ? Number.NaN
                      : Number(event.target.value),
                })
              }
            />
          </div>
          <div className='space-y-2'>
            <Label htmlFor='catalog-visible'>{t('Visible')}</Label>
            <Switch
              id='catalog-visible'
              checked={!props.row.hidden}
              onCheckedChange={(visible) =>
                props.onChange({ hidden: !visible })
              }
            />
          </div>
        </div>
        <div className='space-y-2'>
          <Label htmlFor='catalog-description'>{t('Group description')}</Label>
          <Textarea
            id='catalog-description'
            rows={6}
            value={props.row.description ?? props.row.default_description ?? ''}
            onChange={(event) =>
              props.onChange({ description: event.target.value })
            }
            className='min-w-0 resize-y'
          />
        </div>
      </fieldset>
    </div>
  )
}
