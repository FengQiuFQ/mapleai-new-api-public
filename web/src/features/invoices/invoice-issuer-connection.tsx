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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { SecureVerificationDialog } from '@/features/auth/secure-verification/components/secure-verification-dialog'
import { handleServerError } from '@/lib/handle-server-error'
import { useAuthStore } from '@/stores/auth-store'

import { getInvoiceUpstreamStatus, INVOICE_QUERY_KEY } from './api'
import type { InvoiceConfig } from './types'
import { useInvoiceLifecycle } from './use-invoice-lifecycle'
import { useInvoiceOperation } from './use-invoice-operation'

export function InvoiceIssuerConnection({ config }: { config: InvoiceConfig }) {
  const { t } = useTranslation()
  const userId = useAuthStore((state) => state.auth.user?.id)
  const sessionId = useAuthStore((state) => state.auth.session?.sid)
  const actor = useAuthStore(
    (state) => `${state.auth.user?.role}:${state.auth.user?.subsite_id}`
  )
  const role = useAuthStore((state) => state.auth.user?.role)
  const client = useQueryClient()
  const lifecycle = useInvoiceLifecycle()
  const operation = useInvoiceOperation()
  const [draft, setDraft] = useState<{ url: string; enabled: boolean } | null>(
    null
  )
  const [testVersion, setTestVersion] = useState<number | null>(null)
  const status = useQuery({
    queryKey: [
      ...INVOICE_QUERY_KEY,
      userId,
      sessionId,
      actor,
      'upstream-status',
    ],
    queryFn: ({ signal }) => getInvoiceUpstreamStatus(signal),
    enabled: role === 100,
    refetchOnWindowFocus: false,
  })
  const callback = {
    url:
      status.data?.webhook_url ||
      `${window.location.origin}/api/invoice/webhook`,
    enabled: status.data?.webhook_enabled ?? false,
    ...draft,
  }
  const disabled =
    operation.busy || status.isFetching || !config.api_key_configured
  let connectionLabel = 'Invoice issuer not configured'
  if (status.data?.configured) connectionLabel = 'Invoice issuer unavailable'
  if (status.data?.connected) connectionLabel = 'Invoice issuer connected'

  async function perform(
    action: 'webhook_save' | 'webhook_test',
    version: number
  ) {
    if (operation.busy) return
    setTestVersion(null)
    const attempt = lifecycle.begin()
    try {
      const result = await operation.run(action, 0, {
        version,
        ...(action === 'webhook_save' ? callback : {}),
      })
      if (result && attempt.valid()) {
        toast.success(
          t(
            action === 'webhook_save'
              ? 'Invoice callback configuration saved'
              : 'Invoice callback test submitted'
          )
        )
        await client.invalidateQueries({ queryKey: INVOICE_QUERY_KEY })
      }
    } catch (error) {
      if (attempt.valid()) handleServerError(error)
    } finally {
      attempt.finish()
    }
  }

  if (role !== 100) return null
  return (
    <section className='space-y-4'>
      <div className='flex flex-wrap items-center justify-between gap-3'>
        <h3 className='font-medium'>{t('Invoice issuer connection')}</h3>
        <Button
          variant='outline'
          disabled={status.isFetching || operation.busy}
          onClick={() => void status.refetch()}
        >
          {t('Refresh invoice issuer status')}
        </Button>
      </div>
      {status.isLoading && <LoadingState />}
      {status.isError && (
        <ErrorState
          title={t('Failed to load invoice issuer status')}
          onRetry={() => void status.refetch()}
        />
      )}
      {status.data && (
        <div className='space-y-3 rounded-xl border p-4'>
          <StatusBadge
            copyable={false}
            variant={status.data.connected ? 'success' : 'warning'}
            label={t(connectionLabel)}
          />
          {status.data.error_message && (
            <p role='status' className='text-muted-foreground text-sm'>
              {t(status.data.error_message)}
            </p>
          )}
          {status.data.connected && (
            <dl className='grid grid-cols-[auto_1fr] gap-x-4 gap-y-2 text-sm'>
              <dt className='text-muted-foreground'>
                {t('Invoice issuer balance')}
              </dt>
              <dd className='tabular-nums'>
                {status.data.balance || '—'} {status.data.currency}
              </dd>
              <dt className='text-muted-foreground'>
                {t('Estimated processing time')}
              </dt>
              <dd>{status.data.processing_days || '—'}</dd>
            </dl>
          )}
          {status.data.rates && Object.keys(status.data.rates).length > 0 && (
            <div className='space-y-2 text-sm'>
              <h4 className='font-medium'>
                {t('Invoice issuer service fee rates')}
              </h4>
              <dl className='grid grid-cols-[auto_1fr] gap-x-4 gap-y-2'>
                {Object.entries(status.data.rates).map(([rate, fee]) => (
                  <div key={rate} className='contents'>
                    <dt className='text-muted-foreground'>
                      {rate === 'EXEMPT'
                        ? t('Tax exempt')
                        : `${rate.replace(/%$/, '')}%`}
                    </dt>
                    <dd className='tabular-nums'>{fee}%</dd>
                  </div>
                ))}
              </dl>
            </div>
          )}
        </div>
      )}
      <form
        className='space-y-4'
        onSubmit={(event) => {
          event.preventDefault()
          void perform('webhook_save', config.version)
        }}
      >
        <fieldset disabled={disabled} className='space-y-4'>
          <div className='space-y-2'>
            <Label htmlFor='invoice-callback-url'>
              {t('Invoice callback URL')}
            </Label>
            <Input
              id='invoice-callback-url'
              type='url'
              value={callback.url}
              onChange={(event) =>
                setDraft({ ...callback, url: event.target.value })
              }
              maxLength={2048}
              required
            />
            <p className='text-muted-foreground text-sm'>
              {t(
                'Use the HTTPS address of this site with the path /api/invoice/webhook. Callback credentials are stored securely by the server.'
              )}
            </p>
          </div>
          <div className='flex items-center justify-between gap-4'>
            <Label htmlFor='invoice-callback-enabled'>
              {t('Enable invoice callbacks')}
            </Label>
            <Switch
              id='invoice-callback-enabled'
              checked={callback.enabled}
              onCheckedChange={(enabled) => setDraft({ ...callback, enabled })}
            />
          </div>
          <div className='flex flex-wrap gap-2'>
            <Button type='submit'>
              {t('Save invoice callback configuration')}
            </Button>
            <Button
              variant='outline'
              type='button'
              disabled={
                !status.data?.connected ||
                !status.data.webhook_enabled ||
                !config.webhook_secret_configured
              }
              onClick={() => setTestVersion(config.version)}
            >
              {t('Test invoice callback')}
            </Button>
          </div>
        </fieldset>
      </form>
      <ConfirmDialog
        open={testVersion !== null}
        onOpenChange={(open) => {
          if (!open) setTestVersion(null)
        }}
        title={t('Test invoice callback')}
        desc={t(
          'This sends a test callback from the invoice issuer to the saved endpoint. Continue only after checking the saved callback configuration.'
        )}
        isLoading={operation.busy}
        handleConfirm={() => {
          if (testVersion !== null) void perform('webhook_test', testVersion)
        }}
      />
      <SecureVerificationDialog {...operation.dialogProps} />
    </section>
  )
}
