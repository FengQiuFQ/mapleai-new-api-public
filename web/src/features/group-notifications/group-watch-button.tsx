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
import { Link } from '@tanstack/react-router'
import { Bell, BellRing, Loader2, Settings2 } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'

import type { GroupNotificationPreferences } from './api'
import { useGroupNotifications } from './use-group-notifications'

export function GroupWatchButton(props: { group: string; label: string }) {
  const { t } = useTranslation()
  const { query, subscriptions } = useGroupNotifications()
  const subscribed =
    query.data?.subscriptions.some((item) => item.group === props.group) ??
    false
  const pending = subscriptions.isPending
  const action = query.isError
    ? t('Retry loading subscriptions')
    : t(subscribed ? 'Unfollow {{group}}' : 'Follow {{group}}', {
        group: props.label,
      })
  let Icon = Bell
  if (pending) {
    Icon = Loader2
  } else if (subscribed) {
    Icon = BellRing
  }

  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <Button
            type='button'
            variant='ghost'
            size='icon-sm'
            aria-label={action}
            aria-pressed={subscribed}
            disabled={pending || query.isLoading}
            onClick={() =>
              query.isError
                ? void query.refetch()
                : subscriptions.mutate({
                    group: props.group,
                    subscribed: !subscribed,
                  })
            }
          />
        }
      >
        <Icon
          aria-hidden='true'
          className={pending ? 'size-4 animate-spin' : 'size-4'}
        />
      </TooltipTrigger>
      <TooltipContent>{action}</TooltipContent>
    </Tooltip>
  )
}

export function GroupNotificationSettings() {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const { query, preferences } = useGroupNotifications()
  const data = query.data
  const fields: Array<{
    key: keyof GroupNotificationPreferences
    label: string
  }> = [
    { key: 'enabled', label: 'Receive group notifications' },
    { key: 'price_changes', label: 'Price changes' },
    { key: 'availability', label: 'Unavailable and recovered' },
    { key: 'email', label: 'Email' },
    { key: 'bark', label: 'Bark' },
  ]

  return (
    <>
      <Button type='button' variant='outline' onClick={() => setOpen(true)}>
        <Settings2 aria-hidden='true' className='size-4' />
        {t('Notification preferences')}
      </Button>
      <Dialog
        open={open}
        onOpenChange={(nextOpen) => {
          setOpen(nextOpen)
          if (nextOpen) void query.refetch()
        }}
        title={t('Group notifications')}
        description={t(
          'Follow a group to receive price changes and availability alerts.'
        )}
        contentClassName='sm:max-w-lg'
      >
        {query.isError && (
          <Button variant='outline' onClick={() => void query.refetch()}>
            {t('Retry loading subscriptions')}
          </Button>
        )}
        {!query.isError && !data && <p role='status'>{t('Loading...')}</p>}
        {!query.isError && data && (
          <div className='space-y-4'>
            {fields.map(({ key, label }) => {
              const destinationMissing =
                (key === 'email' || key === 'bark') && !data.channels[key]
              const disabled =
                preferences.isPending ||
                (destinationMissing && !data.preferences[key]) ||
                (key !== 'enabled' && !data.preferences.enabled)
              return (
                <div
                  key={key}
                  className='flex items-center justify-between gap-4'
                >
                  <Label htmlFor={`group-notifications-${key}`}>
                    {t(label)}
                  </Label>
                  <Switch
                    id={`group-notifications-${key}`}
                    checked={data.preferences[key]}
                    disabled={disabled}
                    onCheckedChange={(checked) =>
                      preferences.mutate({ [key]: checked })
                    }
                  />
                </div>
              )
            })}
            {preferences.isPending && (
              <p role='status' className='text-muted-foreground text-xs'>
                {t('Saving...')}
              </p>
            )}
            <p className='text-muted-foreground text-xs'>
              {t(
                'Email alerts go to your account email. Bark uses your profile notification settings.'
              )}
            </p>
            <Link
              to='/profile'
              className='text-primary text-sm underline underline-offset-4'
            >
              {t('Configure notification destinations')}
            </Link>
            {(data.delivery_summary.unknown ?? 0) > 0 && (
              <p role='status' className='text-muted-foreground text-xs'>
                {t(
                  '{{count}} notifications have an unconfirmed delivery result.',
                  { count: data.delivery_summary.unknown }
                )}
              </p>
            )}
          </div>
        )}
      </Dialog>
    </>
  )
}
