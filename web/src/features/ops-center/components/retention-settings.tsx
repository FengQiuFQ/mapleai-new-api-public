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
import { useCallback, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { useOperationLifetime } from '@/features/subsites/hooks/use-operation-lifetime'
import { handleServerError } from '@/lib/handle-server-error'
import { useAuthStore } from '@/stores/auth-store'

import { getOpsSettings, updateOpsSettings } from '../api'

export function RetentionSettings() {
  const { t } = useTranslation()
  const actor = useAuthStore(
    (state) => `${state.auth.user?.id}:${state.auth.session?.sid}`
  )
  const settings = useQuery({
    queryKey: ['ops-center', actor, 'settings'],
    queryFn: ({ signal }) => getOpsSettings(signal),
    retry: false,
  })
  return (
    <section className='bg-card space-y-3 rounded-lg border p-4 sm:p-5'>
      <h2 className='text-sm font-semibold'>{t('Retention days')}</h2>
      {settings.isPending && <LoadingState className='min-h-24' size='sm' />}
      {settings.isError && !settings.data && (
        <ErrorState
          className='min-h-24'
          onRetry={() => void settings.refetch()}
        />
      )}
      {settings.data && (
        <RetentionForm
          key={`${actor}:${settings.data.retention_days}`}
          actor={actor}
          currentDays={settings.data.retention_days}
        />
      )}
    </section>
  )
}

function RetentionForm({
  currentDays,
  actor,
}: {
  currentDays: number
  actor: string
}) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const [value, setValue] = useState(String(currentDays))
  const [confirmOpen, setConfirmOpen] = useState(false)
  const [busy, setBusy] = useState(false)
  const request = useRef<AbortController | null>(null)
  const cancel = useCallback(() => request.current?.abort(), [])
  const lifetime = useOperationLifetime(cancel, () => {
    setConfirmOpen(false)
    setBusy(false)
  })
  const days = Number(value)
  const valid = /^\d+$/.test(value) && Number.isInteger(days) && days <= 365
  const save = async () => {
    if (busy || !valid) return
    const current = lifetime.capture()
    const controller = new AbortController()
    request.current = controller
    setBusy(true)
    try {
      const data = await updateOpsSettings(days, controller.signal)
      if (current()) {
        setConfirmOpen(false)
        toast.success(t('Saved successfully'))
        client.setQueryData(['ops-center', actor, 'settings'], data)
      }
    } catch (error) {
      if (current() && !controller.signal.aborted) handleServerError(error)
    } finally {
      if (current()) setBusy(false)
      if (request.current === controller) request.current = null
    }
  }
  return (
    <>
      <form
        className='space-y-3'
        onSubmit={(event) => {
          event.preventDefault()
          if (!valid || busy || days === currentDays) return
          if (days > 0 && (currentDays === 0 || days < currentDays)) {
            setConfirmOpen(true)
          } else {
            void save()
          }
        }}
      >
        <p className='text-muted-foreground text-xs'>
          {t(
            'Keep error event metadata for 1–365 days. Set 0 to disable automatic cleanup. Request logs have their own retention settings.'
          )}
        </p>
        <div className='flex flex-wrap items-end gap-3'>
          <div className='space-y-1.5'>
            <Label htmlFor='ops-retention-days'>{t('Retention days')}</Label>
            <Input
              id='ops-retention-days'
              type='number'
              min={0}
              max={365}
              step={1}
              value={value}
              onChange={(event) => setValue(event.target.value)}
              className='w-36'
              disabled={busy}
              aria-invalid={!valid}
            />
          </div>
          <Button
            type='submit'
            disabled={!valid || days === currentDays || busy}
          >
            {busy ? t('Saving...') : t('Save')}
          </Button>
        </div>
      </form>
      <ConfirmDialog
        open={confirmOpen}
        onOpenChange={(open) => {
          if (!busy) setConfirmOpen(open)
        }}
        title={t('Shorten error event retention?')}
        desc={t(
          'The next maintenance task will permanently remove error event metadata and its resolution history older than {{days}} days.',
          { days }
        )}
        confirmText={t('Save')}
        destructive
        isLoading={busy}
        handleConfirm={() => void save()}
      />
    </>
  )
}
