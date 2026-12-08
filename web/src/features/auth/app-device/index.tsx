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
import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation, useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { z } from 'zod'

import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { handleServerError } from '@/lib/handle-server-error'
import { AuthOperationError } from '@/lib/secure-verification'
import { useAuthStore } from '@/stores/auth-store'

import { AuthLayout } from '../auth-layout'
import { SecureVerificationDialog } from '../secure-verification/components/secure-verification-dialog'
import { useSecureVerification } from '../secure-verification/hooks/use-secure-verification'
import { decideDevice, inspectDevice } from './api'

const codeSchema = z.object({
  code: z
    .string()
    .trim()
    .regex(
      /^[A-HJ-NP-Z2-9]{4}-?[A-HJ-NP-Z2-9]{4}$/i,
      'Enter the code shown in your application.'
    ),
})

export function AppDeviceAuthorization(props: { initialCode?: string }) {
  const { t } = useTranslation()
  const user = useAuthStore((state) => state.auth.user)
  const [code, setCode] = useState(props.initialCode ?? '')
  const [decision, setDecision] = useState<boolean | null>(null)
  const verification = useSecureVerification()
  const form = useForm<z.infer<typeof codeSchema>>({
    resolver: zodResolver(codeSchema),
    defaultValues: { code: props.initialCode ?? '' },
  })
  const authorization = useQuery({
    queryKey: ['app-device', code],
    queryFn: ({ signal }) => inspectDevice(code, signal),
    enabled: code.length > 0,
    retry: false,
    meta: { errorToast: false },
  })
  const mutation = useMutation({
    mutationFn: (input: {
      requestID: string
      approve: boolean
      proof?: string
    }) => decideDevice(input.requestID, input.approve, input.proof),
    onSuccess: (result) => setDecision(result.approved),
  })
  const busy = mutation.isPending || verification.isActive

  const approve = async () => {
    const current = authorization.data
    if (!current || busy) return
    try {
      const proof = await verification.requestVerification(current.operation)
      if (proof) {
        mutation.mutate({
          requestID: current.request_id,
          approve: true,
          proof: proof.proof_token,
        })
      }
    } catch (error) {
      handleServerError(error)
    }
  }

  return (
    <AuthLayout>
      <Card>
        <CardHeader>
          <CardTitle>{t('Authorize application')}</CardTitle>
          <CardDescription>
            {t('Only continue if you started this request in Maple Code.')}
          </CardDescription>
        </CardHeader>
        <CardContent className='space-y-5'>
          {decision !== null ? (
            <p role='status'>
              {decision
                ? t('Application authorized. Return to your application.')
                : t('Authorization denied.')}
            </p>
          ) : (
            <>
              <form
                className='space-y-2'
                onSubmit={form.handleSubmit((values) => setCode(values.code))}
              >
                <Label htmlFor='device-code'>{t('Device code')}</Label>
                <div className='flex gap-2'>
                  <Input
                    id='device-code'
                    autoComplete='off'
                    maxLength={9}
                    disabled={busy}
                    aria-invalid={Boolean(form.formState.errors.code)}
                    {...form.register('code')}
                  />
                  <Button type='submit' variant='outline' disabled={busy}>
                    {t('Continue')}
                  </Button>
                </div>
                {form.formState.errors.code && (
                  <p role='alert' className='text-destructive text-sm'>
                    {t('Enter the code shown in your application.')}
                  </p>
                )}
              </form>
              {authorization.isFetching && <LoadingState />}
              {authorization.isError && (
                <ErrorState
                  description={t(
                    AuthOperationError.from(authorization.error).message
                  )}
                  onRetry={() => {
                    void authorization.refetch()
                  }}
                />
              )}
              {authorization.data &&
                !authorization.isFetching &&
                !authorization.isError && (
                  <>
                    <dl className='space-y-2 text-sm'>
                      <div>
                        <dt className='text-muted-foreground'>
                          {t('Device code')}
                        </dt>
                        <dd className='font-mono text-lg'>
                          {authorization.data.user_code}
                        </dd>
                      </div>
                      <div>
                        <dt className='text-muted-foreground'>
                          {t('Application')}
                        </dt>
                        <dd>Maple Code</dd>
                      </div>
                      <div>
                        <dt className='text-muted-foreground'>{t('Device')}</dt>
                        <dd className='break-words'>
                          {authorization.data.device_name}
                        </dd>
                      </div>
                      <div>
                        <dt className='text-muted-foreground'>
                          {t('Account')}
                        </dt>
                        <dd className='break-words'>{user?.username}</dd>
                      </div>
                    </dl>
                    <p className='text-muted-foreground text-sm'>
                      {t(
                        'This application can manage your account and inference API keys. Confirm that the code matches your application.'
                      )}
                    </p>
                    <div className='flex justify-end gap-2'>
                      <Button
                        variant='outline'
                        disabled={busy}
                        onClick={() => {
                          if (authorization.data) {
                            mutation.mutate({
                              requestID: authorization.data.request_id,
                              approve: false,
                            })
                          }
                        }}
                      >
                        {t('Deny')}
                      </Button>
                      <Button
                        disabled={busy}
                        onClick={() => {
                          void approve()
                        }}
                      >
                        {t('Authorize')}
                      </Button>
                    </div>
                  </>
                )}
            </>
          )}
        </CardContent>
      </Card>
      <SecureVerificationDialog {...verification.dialogProps} />
    </AuthLayout>
  )
}
