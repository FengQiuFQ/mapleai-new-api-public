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
import { useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { ShieldAlert, X } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { get2FAStatus } from '@/features/security/api'

const DISMISSED_STORAGE_KEY = 'api-keys:2fa-reminder-dismissed'

function readDismissed(): boolean {
  try {
    return window.localStorage.getItem(DISMISSED_STORAGE_KEY) === '1'
  } catch {
    return false
  }
}

/**
 * Asks users without two-factor authentication to turn it on, since anyone
 * who signs in to the account can reveal and copy every key. Shown only once
 * the status says it is off; dismissing it is remembered on this device.
 */
export function TwoFactorReminder() {
  const { t } = useTranslation()
  const [dismissed, setDismissed] = useState(readDismissed)
  const { data } = useQuery({
    queryKey: ['keys', '2fa-status'],
    queryFn: () => get2FAStatus(),
    enabled: !dismissed,
    staleTime: 5 * 60 * 1000,
    // A reminder is optional: a failed check simply leaves it out.
    meta: { errorToast: false },
  })

  if (dismissed || data?.enabled !== false) return null

  const handleDismiss = () => {
    setDismissed(true)
    try {
      window.localStorage.setItem(DISMISSED_STORAGE_KEY, '1')
    } catch {
      /* storage unavailable: hide for this visit only */
    }
  }

  return (
    <Alert
      role='status'
      className='flex flex-wrap items-center gap-x-3 gap-y-2 py-2'
    >
      <ShieldAlert aria-hidden='true' className='text-warning shrink-0' />
      <div className='min-w-0 flex-1'>
        <AlertTitle>{t('Turn on two-factor authentication')}</AlertTitle>
        <AlertDescription>
          {t(
            'Anyone who signs in to your account can reveal and copy your keys.'
          )}
        </AlertDescription>
      </div>
      <div className='flex shrink-0 items-center gap-1'>
        <Button
          variant='outline'
          size='sm'
          render={<Link to='/profile' hash='security' />}
        >
          {t('Set up')}
        </Button>
        <Button
          variant='ghost'
          size='icon-sm'
          aria-label={t('Dismiss')}
          onClick={handleDismiss}
        >
          <X aria-hidden='true' />
        </Button>
      </div>
    </Alert>
  )
}
