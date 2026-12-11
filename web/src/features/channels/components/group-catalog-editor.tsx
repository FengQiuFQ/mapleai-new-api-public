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

import { MultiSelect } from '@/components/multi-select'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { getFreeFastWindow } from '@/lib/free-fast'
import { GROUP_PLATFORMS, GROUP_PLATFORM_INFO } from '@/lib/group-provider'

import type { ChannelGroupDisplay } from '../lib/channel-groups'
import { GroupCyberPolicyFields } from './group-cyber-policy-fields'

export function GroupCatalogEditor(props: {
  row: ChannelGroupDisplay
  disabled: boolean
  canEditRatio: boolean
  onBack: () => void
  onChange: (patch: Partial<ChannelGroupDisplay>) => void
  channels?: { id: number; name: string; group: string }[]
}) {
  const { t } = useTranslation()
  const invalidFastWindow =
    props.row.free_fast_enabled &&
    getFreeFastWindow(props.row, Date.now()) === null
  const selectedChannels = (props.row.free_fast_channel_ids ?? []).map(String)
  const channelOptions = (props.channels ?? [])
    .filter((channel) =>
      channel.group.split(',').some((group) => group.trim() === props.row.value)
    )
    .map((channel) => ({
      value: String(channel.id),
      label: `${channel.name} (#${channel.id})`,
    }))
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
            <p className='text-muted-foreground text-xs'>
              {t(
                'This public name and description are shared by API keys, service status and the model catalog.'
              )}
            </p>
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
              disabled={props.disabled}
              checked={!props.row.hidden}
              onCheckedChange={(visible) =>
                props.onChange({ hidden: !visible })
              }
            />
            <p className='text-muted-foreground text-xs'>
              {t(
                'Apply visibility to channel status, API key choices and the model catalog.'
              )}
            </p>
          </div>
        </div>
        {props.row.value !== 'auto' && props.row.ratio !== undefined && (
          <div className='space-y-2'>
            <Label htmlFor='catalog-ratio'>{t('Group Ratio')}</Label>
            <Input
              id='catalog-ratio'
              type='number'
              min={0}
              step='any'
              disabled={!props.canEditRatio}
              aria-describedby='catalog-ratio-description'
              aria-invalid={
                !Number.isFinite(props.row.ratio) || props.row.ratio < 0
              }
              value={Number.isFinite(props.row.ratio) ? props.row.ratio : ''}
              onChange={(event) =>
                props.onChange({ ratio: event.target.valueAsNumber })
              }
            />
            <p
              id='catalog-ratio-description'
              className='text-muted-foreground text-xs'
            >
              {t(
                'Shared with group pricing settings. User-group overrides and independent media rates still apply.'
              )}
              {!props.canEditRatio &&
                ` ${t('Only the super administrator can change group ratios.')}`}
            </p>
          </div>
        )}
        {props.row.value !== 'auto' && (
          <div className='space-y-3 rounded-lg border p-3'>
            <div className='flex items-center justify-between gap-3'>
              <Label htmlFor='catalog-free-fast'>{t('Free Fast')}</Label>
              <Switch
                id='catalog-free-fast'
                disabled={props.disabled}
                checked={props.row.free_fast_enabled === true}
                onCheckedChange={(enabled) =>
                  props.onChange({ free_fast_enabled: enabled })
                }
              />
            </div>
            {props.row.free_fast_enabled && (
              <>
                <div className='grid grid-cols-2 gap-3'>
                  <div className='space-y-2'>
                    <Label htmlFor='catalog-fast-start'>
                      {t('Start time (UTC+8)')}
                    </Label>
                    <Input
                      id='catalog-fast-start'
                      type='time'
                      required
                      aria-invalid={invalidFastWindow || undefined}
                      value={props.row.free_fast_start_time ?? '14:00'}
                      onChange={(event) =>
                        props.onChange({
                          free_fast_start_time: event.target.value,
                        })
                      }
                    />
                  </div>
                  <div className='space-y-2'>
                    <Label htmlFor='catalog-fast-end'>
                      {t('End time (UTC+8)')}
                    </Label>
                    <Input
                      id='catalog-fast-end'
                      type='time'
                      required
                      aria-invalid={invalidFastWindow || undefined}
                      value={props.row.free_fast_end_time ?? '17:00'}
                      onChange={(event) =>
                        props.onChange({
                          free_fast_end_time: event.target.value,
                        })
                      }
                    />
                  </div>
                </div>
                {invalidFastWindow && (
                  <p className='text-destructive text-xs' role='alert'>
                    {t('Choose different start and end times.')}
                  </p>
                )}
                <div className='space-y-2'>
                  <Label htmlFor='catalog-fast-channels'>
                    {t('Free Fast channels')}
                  </Label>
                  <MultiSelect
                    id='catalog-fast-channels'
                    options={channelOptions}
                    selected={selectedChannels}
                    onChange={(values) =>
                      props.onChange({
                        free_fast_channel_ids: values.map(Number),
                      })
                    }
                    placeholder={t('All channels in this group')}
                    disabled={props.disabled}
                    maxVisibleChips={3}
                  />
                  <p className='text-muted-foreground text-xs'>
                    {t('Leave empty to apply to all channels in this group.')}
                  </p>
                </div>
              </>
            )}
          </div>
        )}
        {props.row.value !== 'auto' && (
          <GroupCyberPolicyFields row={props.row} onChange={props.onChange} />
        )}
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
