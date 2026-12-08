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
import { useNavigate } from '@tanstack/react-router'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { PasswordInput } from '@/components/password-input'
import {
  PasswordConfirmationStatus,
  PasswordStrength,
} from '@/components/password-strength'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { useCountdown } from '@/hooks/use-countdown'
import { api } from '@/lib/api'
import { handleServerError } from '@/lib/handle-server-error'
import { accountPasswordSchema } from '@/lib/password-policy'
import { AuthOperationError } from '@/lib/secure-verification'
import { createServerError } from '@/lib/server-error-message'

import { AuthLayout } from '../auth-layout'
import { AuthCard } from '../components/auth-card'

export type ResetPasswordSearchParams = {
  email?: string
  token?: string
}

type ResetPasswordConfirmProps = ResetPasswordSearchParams

export function ResetPasswordConfirm({
  email,
  token,
}: ResetPasswordConfirmProps) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const [newPassword, setNewPassword] = useState('')
  const [confirmation, setConfirmation] = useState('')
  const [completed, setCompleted] = useState(false)
  const [formError, setFormError] = useState('')
  const [loading, setLoading] = useState(false)
  const {
    secondsLeft,
    isActive,
    start: startCountdown,
  } = useCountdown({ initialSeconds: 30 })

  const isValidResetLink = Boolean(email && token)

  async function handleSubmit() {
    if (!isValidResetLink || !email || !token) {
      toast.error(t('Invalid reset link, please request a new password reset'))
      return
    }

    if (!accountPasswordSchema.safeParse(newPassword).success) {
      setFormError('Password must contain between 8 and 128 characters.')
      return
    }
    if (newPassword !== confirmation) {
      setFormError("Passwords don't match.")
      return
    }
    setFormError('')

    startCountdown()
    setLoading(true)
    try {
      const res = await api.post(
        '/api/user/reset',
        { email, token, password: newPassword },
        {
          skipBusinessError: true,
        } as Record<string, unknown>
      )

      if (res?.data?.success) {
        setCompleted(true)
        setNewPassword('')
        setConfirmation('')
        toast.success(
          t(
            'Password reset successfully. Please sign in with your new password.'
          )
        )
      } else {
        handleServerError(createServerError(res.data, t('Request failed')))
      }
    } catch (error) {
      handleServerError(AuthOperationError.from(error))
    } finally {
      setLoading(false)
    }
  }

  return (
    <AuthLayout>
      <AuthCard
        title={t('Reset password')}
        description={
          completed
            ? t('auth.resetPasswordConfirm.success')
            : t('Choose a new password for your account.')
        }
      >
        <form
          className='space-y-4'
          onSubmit={(event) => {
            event.preventDefault()
            if (!completed) void handleSubmit()
          }}
        >
          {!isValidResetLink && (
            <Alert variant='destructive'>
              <AlertDescription>
                {t('Invalid reset link, please request a new password reset.')}
              </AlertDescription>
            </Alert>
          )}

          <div className='space-y-1.5'>
            <Label htmlFor='email' className='text-[13px]'>
              {t('Email')}
            </Label>
            <Input
              id='email'
              type='email'
              value={email || ''}
              disabled
              placeholder={t('Waiting for email...')}
              className='h-10'
            />
          </div>

          {!completed && (
            <div className='grid gap-4'>
              <div className='space-y-1.5'>
                <Label htmlFor='password' className='text-[13px]'>
                  {t('New password')}
                </Label>
                <PasswordInput
                  id='password'
                  value={newPassword}
                  onChange={(event) => setNewPassword(event.target.value)}
                  autoComplete='new-password'
                  disabled={loading || !isValidResetLink}
                  className='[&_input]:h-10'
                />
                <PasswordStrength value={newPassword} />
              </div>
              <div className='space-y-1.5'>
                <Label htmlFor='confirm-password' className='text-[13px]'>
                  {t('Confirm password')}
                </Label>
                <PasswordInput
                  id='confirm-password'
                  value={confirmation}
                  onChange={(event) => setConfirmation(event.target.value)}
                  autoComplete='new-password'
                  disabled={loading || !isValidResetLink}
                  className='[&_input]:h-10'
                />
                <PasswordConfirmationStatus
                  password={newPassword}
                  confirmation={confirmation}
                />
              </div>
            </div>
          )}

          {formError && (
            <Alert variant='destructive'>
              <AlertDescription>{t(formError)}</AlertDescription>
            </Alert>
          )}

          <Button
            className='h-10 w-full'
            type={completed ? 'button' : 'submit'}
            onClick={
              completed
                ? () => navigate({ to: '/sign-in', replace: true })
                : undefined
            }
            disabled={
              completed ? false : loading || isActive || !isValidResetLink
            }
          >
            {completed && t('auth.resetPasswordConfirm.backToLogin')}
            {!completed &&
              isActive &&
              t('auth.resetPasswordConfirm.retry', {
                seconds: secondsLeft,
              })}
            {!completed && !isActive && t('auth.resetPasswordConfirm.confirm')}
          </Button>

          {!completed && (
            <Button
              type='button'
              variant='link'
              className='w-full'
              onClick={() => navigate({ to: '/sign-in', replace: true })}
            >
              {t('Back to login')}
            </Button>
          )}
        </form>
      </AuthCard>
    </AuthLayout>
  )
}
