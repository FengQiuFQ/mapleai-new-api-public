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
import { Switch } from '@/components/ui/switch'

import type { ChannelGroupDisplay } from '../lib/channel-groups'

export function GroupCyberPolicyFields(props: {
  row: ChannelGroupDisplay
  onChange: (patch: Partial<ChannelGroupDisplay>) => void
}) {
  const { t } = useTranslation()
  const policy = props.row.cyber_policy ?? {
    enabled: false,
    ban_threshold: 5,
    window_minutes: 1440,
    notify_every: 1,
    notify_on_ban: true,
  }
  return (
    <div className='space-y-3 rounded-lg border p-3'>
      <div className='flex items-center justify-between gap-3'>
        <Label htmlFor='catalog-cyber-enabled'>{t('Cyber monitoring')}</Label>
        <Switch
          id='catalog-cyber-enabled'
          checked={policy.enabled}
          onCheckedChange={(enabled) => {
            const next = { ...policy, enabled }
            if (!enabled) {
              for (const [key, min, max, fallback] of [
                ['ban_threshold', 1, 10000, 5],
                ['window_minutes', 1, 43200, 1440],
                ['notify_every', 0, 10000, 1],
              ] as const) {
                if (
                  !Number.isInteger(next[key]) ||
                  next[key] < min ||
                  next[key] > max
                ) {
                  next[key] = fallback
                }
              }
            }
            props.onChange({ cyber_policy: next })
          }}
        />
      </div>
      {policy.enabled && (
        <>
          <p className='text-muted-foreground text-xs'>
            {t(
              'Count confirmed Cyber policy blocks for GPT and Claude across all channels in this group.'
            )}
          </p>
          <div className='grid gap-3 sm:grid-cols-2'>
            {(
              [
                [
                  'ban_threshold',
                  'Disable account after this many blocks',
                  1,
                  10000,
                ],
                ['window_minutes', 'Counting window (minutes)', 1, 43200],
                [
                  'notify_every',
                  'Email every this many blocks (0 disables)',
                  0,
                  10000,
                ],
              ] as const
            ).map(([key, label, min, max]) => (
              <div key={key} className='space-y-2'>
                <Label htmlFor={`catalog-cyber-${key}`}>{t(label)}</Label>
                <Input
                  id={`catalog-cyber-${key}`}
                  type='number'
                  required
                  min={min}
                  max={max}
                  step={1}
                  value={Number.isFinite(policy[key]) ? policy[key] : ''}
                  onChange={(event) =>
                    props.onChange({
                      cyber_policy: {
                        ...policy,
                        [key]: event.target.valueAsNumber,
                      },
                    })
                  }
                />
              </div>
            ))}
          </div>
          <div className='flex items-center justify-between gap-3'>
            <Label htmlFor='catalog-cyber-ban-email'>
              {t('Email when an account is disabled')}
            </Label>
            <Switch
              id='catalog-cyber-ban-email'
              checked={policy.notify_on_ban}
              onCheckedChange={(notify_on_ban) =>
                props.onChange({ cyber_policy: { ...policy, notify_on_ban } })
              }
            />
          </div>
        </>
      )}
    </div>
  )
}
