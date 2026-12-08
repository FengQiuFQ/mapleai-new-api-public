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
import { useMutation, useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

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
import { handleServerError } from '@/lib/handle-server-error'
import { AuthOperationError } from '@/lib/secure-verification'
import { useAuthStore } from '@/stores/auth-store'

import { AuthLayout } from '../auth-layout'
import { SecureVerificationDialog } from '../secure-verification/components/secure-verification-dialog'
import { useSecureVerification } from '../secure-verification/hooks/use-secure-verification'
import { decideTokenProof, inspectTokenProof } from './api'

export function AppTokenProofAuthorization(props: { requestID: string }) {
  const user = useAuthStore((state) => state.auth.user)
  const session = useAuthStore((state) => state.auth.session)
  return (
    <TokenProofRequest
      key={`${props.requestID}:${user?.id}:${session?.sid}`}
      requestID={props.requestID}
    />
  )
}

function TokenProofRequest(props: { requestID: string }) {
  const { t } = useTranslation()
  const user = useAuthStore((state) => state.auth.user)
  const [decision, setDecision] = useState<boolean | null>(null)
  const verification = useSecureVerification()
  const authorization = useQuery({
    queryKey: ['app-token-proof', props.requestID, user?.id],
    queryFn: ({ signal }) => inspectTokenProof(props.requestID, signal),
    retry: false,
    meta: { errorToast: false },
  })
  const mutation = useMutation({
    mutationFn: (input: { approve: boolean; proof?: string }) =>
      decideTokenProof(props.requestID, input.approve, input.proof),
    onSuccess: (result) => setDecision(result.approved),
  })
  const busy = mutation.isPending || verification.isActive

  const approve = async () => {
    if (!authorization.data || busy) return
    try {
      const proof = await verification.requestVerification(
        authorization.data.operation
      )
      if (proof) mutation.mutate({ approve: true, proof: proof.proof_token })
    } catch (error) {
      handleServerError(error)
    }
  }

  return (
    <AuthLayout>
      <Card>
        <CardHeader>
          <CardTitle>{t('Approve application API key')}</CardTitle>
          <CardDescription>
            {t(
              'Only continue if you started this API key request in your application.'
            )}
          </CardDescription>
        </CardHeader>
        <CardContent className='space-y-5'>
          {decision !== null ? (
            <p role='status'>
              {decision
                ? t('API key request approved. Return to your application.')
                : t('Authorization denied.')}
            </p>
          ) : (
            <>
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
                          {t('Account')}
                        </dt>
                        <dd className='break-words'>{user?.username}</dd>
                      </div>
                      <div>
                        <dt className='text-muted-foreground'>
                          {t('Request ID')}
                        </dt>
                        <dd className='font-mono break-all'>
                          {authorization.data.request_id}
                        </dd>
                      </div>
                    </dl>
                    <p className='text-muted-foreground text-sm'>
                      {t(
                        'This approves one inference API key request for your signed-in application. Compare the request ID before continuing.'
                      )}
                    </p>
                    <div className='flex justify-end gap-2'>
                      <Button
                        variant='outline'
                        disabled={busy}
                        onClick={() => mutation.mutate({ approve: false })}
                      >
                        {t('Deny')}
                      </Button>
                      <Button
                        disabled={busy}
                        onClick={() => {
                          void approve()
                        }}
                      >
                        {t('Approve')}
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
