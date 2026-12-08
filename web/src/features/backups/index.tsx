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
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Dialog } from '@/components/dialog'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout/components/section-page-layout'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  SecureVerificationDialog,
  useSecureVerification,
} from '@/features/auth/secure-verification'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { useAuthStore } from '@/stores/auth-store'

import {
  BACKUP_QUERY_KEY,
  executeBackupOperation,
  getBackupConfiguration,
  listBackups,
  prepareBackupOperation,
  type BackupAction,
  type BackupDownload,
  type BackupRecord,
} from './api'
import { StorageSettings } from './storage-settings'

export function Backups() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage)
  const client = useQueryClient()
  const verification = useSecureVerification()
  const { cancel: cancelVerification } = verification
  const [busy, setBusy] = useState(false)
  const active = useRef(true)
  const operation = useRef<AbortController | null>(null)
  const [restore, setRestore] = useState<BackupRecord | null>(null)
  const [deleting, setDeleting] = useState<BackupRecord | null>(null)
  const [confirmation, setConfirmation] = useState('')
  const [acknowledged, setAcknowledged] = useState(false)
  const [downloads, setDownloads] = useState<BackupDownload | null>(null)
  const states: Record<string, string> = {
    pending: t('Pending'),
    running: t('Running'),
    completed: t('Completed'),
    failed: t('Failed'),
    interrupted: t('Interrupted'),
    dumping: t('Exporting database'),
    uploading: t('Uploading archive'),
  }
  const config = useQuery({
    queryKey: [...BACKUP_QUERY_KEY, 'config'],
    queryFn: ({ signal }) => getBackupConfiguration(signal),
  })
  const records = useQuery({
    queryKey: [...BACKUP_QUERY_KEY, 'records'],
    queryFn: ({ signal }) => listBackups(signal),
    enabled: config.data?.enabled === true,
    refetchInterval: (query) =>
      query.state.data?.some(
        (row) => row.status === 'running' || row.restore_status === 'running'
      )
        ? 2000
        : false,
  })
  useEffect(() => {
    active.current = true
    return () => {
      active.current = false
      operation.current?.abort()
      cancelVerification()
    }
  }, [cancelVerification])
  useEffect(
    () =>
      useAuthStore.subscribe((state, previous) => {
        if (
          state.auth.user?.id !== previous.auth.user?.id ||
          state.auth.session?.sid !== previous.auth.session?.sid
        ) {
          operation.current?.abort()
          cancelVerification()
        }
      }),
    [cancelVerification]
  )
  async function run<T>(
    action: BackupAction,
    id: string,
    input: unknown
  ): Promise<T | undefined> {
    if (operation.current) return
    const controller = new AbortController()
    operation.current = controller
    setBusy(true)
    const current = useAuthStore.getState().auth
    const identity = { id: current.user?.id, sid: current.session?.sid }
    const valid = () =>
      active.current &&
      !controller.signal.aborted &&
      useAuthStore.getState().auth.user?.id === identity.id &&
      useAuthStore.getState().auth.session?.sid === identity.sid
    try {
      const raw = JSON.stringify(input)
      const prepared = await prepareBackupOperation(
        action,
        id,
        raw,
        controller.signal
      )
      if (!valid()) return
      const proof = await verification.requestVerification({
        ...prepared,
        title: t('Verify backup operation'),
        description: id || t('Backup settings'),
      })
      if (!proof || !valid()) return
      const result = await executeBackupOperation<T>(
        action,
        id,
        prepared.context.revision,
        raw,
        proof.proof_token,
        controller.signal
      )
      if (!valid()) return
      await client.invalidateQueries({ queryKey: BACKUP_QUERY_KEY })
      return result
    } catch (error) {
      if (valid()) handleServerError(error)
    } finally {
      if (operation.current === controller) operation.current = null
      if (active.current) setBusy(false)
    }
  }
  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t('Backups')}</SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <Button
          variant='outline'
          disabled={busy || config.isFetching}
          onClick={() =>
            void client.invalidateQueries({ queryKey: BACKUP_QUERY_KEY })
          }
        >
          {t('Refresh')}
        </Button>
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <div className='space-y-6'>
          {config.isPending && <LoadingState />}
          {config.isError && (
            <div role='alert'>
              <ErrorState
                title={t('Failed to load backup settings')}
                onRetry={() => void config.refetch()}
              />
            </div>
          )}
          {!config.isPending && !config.isError && !config.data?.enabled && (
            <Card>
              <CardContent>
                {t('Backups are disabled in deployment settings')}
              </CardContent>
            </Card>
          )}
          {!config.isPending && !config.isError && config.data?.enabled && (
            <>
              <p className='text-muted-foreground text-sm'>
                {t(
                  'Backups contain private account and billing data. Use private storage and keep the age private key offline.'
                )}
              </p>
              {!config.data.encryption_key_configured && (
                <p role='alert'>
                  {t(
                    'Persistent encryption must be configured before saving storage credentials.'
                  )}
                </p>
              )}
              {!config.data.restore_allowed &&
                config.data.restore_disabled_reason && (
                  <p className='text-muted-foreground text-sm'>
                    {t(config.data.restore_disabled_reason)}
                  </p>
                )}
              <StorageSettings
                key={config.dataUpdatedAt}
                config={config.data}
                busy={busy}
                run={run}
              />
              <Card>
                <CardHeader>
                  <CardTitle>{t('Backup history')}</CardTitle>
                </CardHeader>
                <CardContent className='space-y-3'>
                  <div className='flex flex-wrap gap-2'>
                    <Button
                      disabled={busy || !config.data.s3_configured}
                      onClick={() =>
                        void run('create', '', {
                          storage_provider: 's3',
                          critical_only:
                            config.data?.schedule?.critical_only ?? false,
                          preserve_remote:
                            config.data?.schedule?.disable_cleanup ?? false,
                          expire_days: config.data?.schedule?.retain_days ?? 14,
                        })
                      }
                    >
                      {t('Create S3 backup')}
                    </Button>
                    <Button
                      variant='outline'
                      disabled={busy || !config.data.github_configured}
                      onClick={() =>
                        void run('create', '', {
                          storage_provider: 'github',
                          critical_only:
                            config.data?.schedule?.critical_only ?? false,
                          preserve_remote:
                            config.data?.schedule?.disable_cleanup ?? false,
                          expire_days: config.data?.schedule?.retain_days ?? 14,
                        })
                      }
                    >
                      {t('Create GitHub backup')}
                    </Button>
                  </div>
                  {records.isError && (
                    <div role='alert'>
                      <ErrorState
                        title={t('Failed to load backup history')}
                        onRetry={() => void records.refetch()}
                      />
                    </div>
                  )}
                  {records.isPending && <LoadingState />}
                  {!records.isError && records.data?.length === 0 && (
                    <EmptyState title={t('No backups yet')} />
                  )}
                  {!records.isError &&
                    records.data?.map((row) => (
                      <div
                        key={row.id}
                        className='flex flex-wrap items-center justify-between gap-3 rounded-lg border p-3'
                      >
                        <div className='min-w-0'>
                          <p className='font-medium break-all'>
                            {row.file_name}
                          </p>
                          <p className='text-muted-foreground text-xs'>
                            {states[row.status] ?? row.status}
                            {row.progress
                              ? ` · ${states[row.progress] ?? row.progress}`
                              : ''}{' '}
                            · {row.backup_type} ·{' '}
                            {formatNumber(row.size_bytes / 1048576, locale)} MiB
                            ·{' '}
                            {row.encrypted ? t('Encrypted') : t('Unencrypted')}
                          </p>
                          <p className='text-muted-foreground text-xs'>
                            {new Date(row.started_at).toLocaleString(locale)}
                            {row.restore_status
                              ? ` · ${t('Restore')}: ${states[row.restore_status] ?? row.restore_status}`
                              : ''}
                          </p>
                          {row.error_message && (
                            <p role='alert'>{t(row.error_message)}</p>
                          )}
                          {row.restore_error && (
                            <p role='alert'>{t(row.restore_error)}</p>
                          )}
                        </div>
                        <div className='flex flex-wrap gap-2'>
                          <Button
                            size='sm'
                            variant='outline'
                            disabled={busy || row.status !== 'completed'}
                            onClick={async () => {
                              const result = await run<BackupDownload>(
                                'download',
                                row.id,
                                {}
                              )
                              if (result) setDownloads(result)
                            }}
                          >
                            {t('Download')}
                          </Button>
                          <Button
                            size='sm'
                            variant='outline'
                            disabled={
                              busy ||
                              row.status === 'running' ||
                              row.restore_status === 'running' ||
                              row.restore_status === 'interrupted'
                            }
                            onClick={() => setDeleting(row)}
                          >
                            {t('Delete')}
                          </Button>
                          <Button
                            size='sm'
                            variant='outline'
                            disabled={
                              busy ||
                              !config.data?.restore_allowed ||
                              row.status !== 'completed' ||
                              row.encrypted ||
                              row.scope === 'critical' ||
                              !!row.restore_status
                            }
                            onClick={() => {
                              setRestore(row)
                              setConfirmation('')
                              setAcknowledged(false)
                            }}
                          >
                            {t('Restore')}
                          </Button>
                        </div>
                      </div>
                    ))}
                  <p className='text-muted-foreground text-xs'>
                    {t(
                      'Encrypted or partial archives require offline restoration. Application restore supports SQLite.'
                    )}
                  </p>
                </CardContent>
              </Card>
            </>
          )}
        </div>
        <ConfirmDialog
          open={deleting !== null}
          onOpenChange={(open) => {
            if (!open && !busy) setDeleting(null)
          }}
          title={t('Delete backup')}
          desc={t('This deletes the remote archive and its backup record.')}
          confirmText={t('Confirm delete')}
          destructive
          isLoading={busy}
          handleConfirm={() => {
            if (!deleting) return
            void run('delete', deleting.id, {}).then((result) => {
              if (result !== undefined) setDeleting(null)
            })
          }}
        >
          <p className='font-medium break-all'>{deleting?.file_name}</p>
        </ConfirmDialog>
        <ConfirmDialog
          open={restore !== null}
          onOpenChange={(open) => {
            if (!open && !busy) setRestore(null)
          }}
          title={t('Restore database backup')}
          desc={t(
            'This replaces current database data. Application requests and workers drain automatically. Stop external database tools and keep a current rollback backup. The site stays in maintenance until an operator reconciles the result and restarts it.'
          )}
          confirmText={t('Confirm restore')}
          destructive
          isLoading={busy}
          disabled={confirmation !== restore?.id || !acknowledged}
          handleConfirm={() => {
            if (restore) {
              void run('restore', restore.id, {
                confirm_record: restore.id,
                confirm_digest: restore.sha256,
                acknowledged: true,
              })
            }
          }}
        >
          <Label htmlFor='restore-id'>
            {t('Type the backup ID to confirm')}: {restore?.id}
          </Label>
          <Input
            id='restore-id'
            value={confirmation}
            onChange={(event) => setConfirmation(event.target.value)}
            disabled={busy}
          />
          <Label className='flex items-center gap-2'>
            <Checkbox
              checked={acknowledged}
              onCheckedChange={setAcknowledged}
              disabled={busy}
            />
            {t(
              'I have verified the archive and stopped external database tools'
            )}
          </Label>
        </ConfirmDialog>
        <Dialog
          open={downloads !== null}
          onOpenChange={(open) => {
            if (!open) setDownloads(null)
          }}
          title={t('Download backup')}
          description={t(
            'Download links expire shortly. Keep archive parts in their displayed order.'
          )}
          bodyClassName='flex flex-col gap-3'
        >
          {downloads?.url && (
            <a href={downloads.url} target='_blank' rel='noreferrer'>
              {t('Download archive')}
            </a>
          )}
          {downloads?.parts?.map((part) => (
            <a
              key={part.index}
              href={part.url}
              target='_blank'
              rel='noreferrer'
            >
              {t('Part')} {formatNumber(part.index, locale)} ·{' '}
              {formatNumber(part.size_bytes / 1048576, locale)} MiB
            </a>
          ))}
        </Dialog>
        <SecureVerificationDialog {...verification.dialogProps} />
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
