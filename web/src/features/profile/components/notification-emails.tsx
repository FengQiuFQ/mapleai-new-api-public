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
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Loader2, MailCheck, Trash2 } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { api } from '@/lib/api'
import { handleServerError } from '@/lib/handle-server-error'
import { requireServerSuccess } from '@/lib/server-error-message'

import type { ApiResponse } from '../types'

interface Mailbox {
  id: number
  email: string
  primary: boolean
  enabled: boolean
}

interface MailboxFlow {
  flow_token: string
  email: string
  expires_at: number
  resend_at: number
}

export function NotificationEmails({ userId }: { userId: number }) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const queryKey = ['profile', userId, 'notification-emails'] as const
  const [email, setEmail] = useState('')
  const [code, setCode] = useState('')
  const [flow, setFlow] = useState<MailboxFlow | null>(null)
  const [busy, setBusy] = useState(false)
  const [now, setNow] = useState(() => Date.now() / 1000)
  const { data, isPending, error } = useQuery({
    queryKey,
    queryFn: async () => {
      const response = await api.get<ApiResponse<Mailbox[]>>(
        '/api/user/notification-emails'
      )
      return requireServerSuccess(response.data).data ?? []
    },
    staleTime: 30_000,
  })

  useEffect(() => {
    if (!flow) return
    const interval = window.setInterval(() => setNow(Date.now() / 1000), 1000)
    return () => window.clearInterval(interval)
  }, [flow])

  const mutate = async (action: () => Promise<void>) => {
    setBusy(true)
    try {
      await action()
    } catch (error) {
      handleServerError(error)
    } finally {
      setBusy(false)
    }
  }

  const send = () =>
    mutate(async () => {
      const response = await api.post<ApiResponse<MailboxFlow>>(
        '/api/user/notification-emails/verification',
        { email }
      )
      const next = requireServerSuccess(response.data).data
      if (!next) throw new Error(t('Failed to send verification code'))
      setFlow(next)
      setCode('')
      setNow(Date.now() / 1000)
      toast.success(t('Verification code sent successfully'))
    })

  const confirm = () =>
    mutate(async () => {
      if (!flow) return
      const response = await api.post<ApiResponse>(
        '/api/user/notification-emails/confirm',
        { flow_token: flow.flow_token, code }
      )
      requireServerSuccess(response.data)
      setFlow(null)
      setEmail('')
      setCode('')
      await client.invalidateQueries({ queryKey })
      toast.success(t('Notification email verified'))
    })

  const update = (mailbox: Mailbox, remove: boolean) =>
    mutate(async () => {
      const path = `/api/user/notification-emails/${mailbox.id}`
      const response = remove
        ? await api.delete<ApiResponse>(path)
        : await api.patch<ApiResponse>(path, { enabled: !mailbox.enabled })
      requireServerSuccess(response.data)
      await client.invalidateQueries({ queryKey })
    })

  const remaining = flow ? Math.max(0, Math.ceil(flow.resend_at - now)) : 0
  const expired = flow !== null && now >= flow.expires_at
  const limitReached = (data?.filter((row) => !row.primary).length ?? 0) >= 3

  return (
    <div className='space-y-3'>
      <div>
        <h4 className='text-sm font-medium'>{t('Notification Email')}</h4>
        <p className='text-muted-foreground mt-1 text-xs'>
          {t(
            'Receive notifications at your account email and up to three verified additional addresses.'
          )}
        </p>
      </div>
      {isPending && (
        <Loader2 className='size-4 animate-spin' aria-label={t('Loading...')} />
      )}
      {error && (
        <p role='alert' className='text-destructive text-sm'>
          {t('Failed to load notification emails')}
        </p>
      )}
      {data?.map((mailbox) => (
        <div
          key={mailbox.id}
          className='flex min-w-0 items-center gap-3 rounded-lg border p-3'
        >
          <MailCheck
            className='text-muted-foreground size-4 shrink-0'
            aria-hidden='true'
          />
          <div className='min-w-0 flex-1'>
            <Label
              htmlFor={`notification-email-${mailbox.id}`}
              className='text-sm break-all'
            >
              {mailbox.email}
            </Label>
            <p className='text-muted-foreground text-xs'>
              {mailbox.primary ? t('Account email') : t('Verified')}
            </p>
          </div>
          <Switch
            id={`notification-email-${mailbox.id}`}
            checked={mailbox.enabled}
            disabled={busy}
            onCheckedChange={() => void update(mailbox, false)}
          />
          {!mailbox.primary && (
            <Button
              size='icon'
              variant='ghost'
              disabled={busy}
              onClick={() => void update(mailbox, true)}
              aria-label={t('Remove notification email {{email}}', {
                email: mailbox.email,
              })}
            >
              <Trash2 className='size-4' />
            </Button>
          )}
        </div>
      ))}
      {!limitReached && (
        <div className='space-y-2.5 rounded-lg border p-3'>
          <Label htmlFor='additional-notification-email'>
            {t('Add notification email')}
          </Label>
          <div className='flex flex-col gap-2 sm:flex-row'>
            <Input
              id='additional-notification-email'
              type='email'
              autoComplete='email'
              maxLength={50}
              value={email}
              disabled={busy || flow !== null}
              onChange={(event) => setEmail(event.target.value)}
            />
            <Button
              type='button'
              variant='outline'
              disabled={busy || !email.trim() || remaining > 0}
              onClick={() => void send()}
            >
              {remaining > 0
                ? t('Resend in {{seconds}}s', { seconds: remaining })
                : t('Send verification code')}
            </Button>
          </div>
          {flow && (
            <div className='space-y-2.5'>
              <Label htmlFor='notification-email-code'>
                {t('Verification code')}
              </Label>
              <div className='flex flex-col gap-2 sm:flex-row'>
                <Input
                  id='notification-email-code'
                  value={code}
                  inputMode='numeric'
                  autoComplete='one-time-code'
                  maxLength={6}
                  onChange={(event) =>
                    setCode(event.target.value.replaceAll(/\D/g, ''))
                  }
                  disabled={busy || expired}
                />
                <Button
                  type='button'
                  onClick={() => void confirm()}
                  disabled={busy || expired || code.length !== 6}
                >
                  {t('Verify email')}
                </Button>
                <Button
                  type='button'
                  variant='ghost'
                  disabled={busy}
                  onClick={() => {
                    setFlow(null)
                    setCode('')
                  }}
                >
                  {t('Cancel')}
                </Button>
              </div>
              {expired && (
                <p role='alert' className='text-destructive text-sm'>
                  {t('Verification code has expired. Request a new code.')}
                </p>
              )}
            </div>
          )}
        </div>
      )}
    </div>
  )
}
