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
import { KeyRound, Loader2, ShieldAlert } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Dialog } from '@/components/dialog'
import { StatusBadge } from '@/components/status-badge'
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
import { Skeleton } from '@/components/ui/skeleton'
import {
  usePasskeyManagement,
  type PasskeyCredentialSummary,
} from '@/features/auth/passkey'
import {
  SecureVerificationDialog,
  useSecureVerification,
} from '@/features/auth/secure-verification'
import { toIntlLocale } from '@/i18n/languages'
import { formatTimestampRelative } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { AuthOperationError } from '@/lib/secure-verification'

interface PasskeyCardProps {
  loading: boolean
}

export function PasskeyCard(props: PasskeyCardProps) {
  const { t, i18n } = useTranslation()
  const management = usePasskeyManagement()
  const verification = useSecureVerification()
  const [name, setName] = useState('')
  const [renameTarget, setRenameTarget] =
    useState<PasskeyCredentialSummary | null>(null)
  const [renameName, setRenameName] = useState('')
  const [removeTarget, setRemoveTarget] =
    useState<PasskeyCredentialSummary | null>(null)
  const busy =
    management.registering ||
    management.removing ||
    management.renaming ||
    verification.isActive
  const credentials = management.status?.credentials ?? []
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)

  function displayTime(value?: string | null) {
    return value && !Number.isNaN(Date.parse(value))
      ? formatTimestampRelative(Date.parse(value), 'milliseconds', locale)
      : t('Not used yet')
  }

  async function addPasskey() {
    if (busy) return
    const proof = await verification.requestVerification({
      scope: 'passkey.register',
    })
    if (!proof) return
    try {
      const result = await management.register(
        proof.proof_token,
        name.trim() || 'Passkey'
      )
      setName('')
      toast.success(t('Passkey registered successfully'))
      if (result?.notification_warning) {
        toast.warning(
          t(
            'The change succeeded, but the notification email could not be sent.'
          )
        )
      }
    } catch (error) {
      const failure = AuthOperationError.from(error)
      if (failure.code !== 'AUTH_CANCELLED') handleServerError(failure)
    }
  }

  async function removePasskey() {
    if (busy || !removeTarget) return
    const target = removeTarget
    setRemoveTarget(null)
    const proof = await verification.requestVerification({
      scope: 'passkey.delete',
      context: { credential_id: target.id },
    })
    if (!proof) return
    try {
      const result = await management.remove(proof.proof_token, target.id)
      toast.success(t('Passkey removed successfully'))
      if (result?.notification_warning) {
        toast.warning(
          t(
            'The change succeeded, but the notification email could not be sent.'
          )
        )
      }
    } catch (error) {
      const failure = AuthOperationError.from(error)
      if (failure.code !== 'AUTH_CANCELLED') handleServerError(failure)
    }
  }

  async function renamePasskey() {
    if (busy || !renameTarget || !renameName.trim()) return
    try {
      await management.rename(renameTarget.id, renameName.trim())
      setRenameTarget(null)
      toast.success(t('Passkey renamed successfully'))
    } catch (error) {
      handleServerError(AuthOperationError.from(error))
    }
  }

  if (props.loading || (management.loading && !management.status)) {
    return (
      <Card>
        <CardHeader>
          <Skeleton className='h-6 w-48' />
        </CardHeader>
        <CardContent>
          <Skeleton className='h-20 w-full' />
        </CardContent>
      </Card>
    )
  }

  return (
    <>
      <Card data-card-hover='false' className='gap-0 overflow-hidden py-0'>
        <CardHeader className='p-3 sm:p-5'>
          <CardTitle className='flex items-center gap-2'>
            <KeyRound className='size-4' aria-hidden='true' />
            {t('Passkey Login')}
          </CardTitle>
          <CardDescription>
            {t('Use Passkey to sign in without entering your password.')}
          </CardDescription>
        </CardHeader>
        <CardContent className='space-y-4 p-3 sm:p-5'>
          {management.statusError ? (
            <div className='space-y-3'>
              <p role='alert'>{t(management.statusError)}</p>
              <Button
                variant='outline'
                onClick={() => void management.fetchStatus()}
              >
                {t('Retry')}
              </Button>
            </div>
          ) : (
            <>
              <form
                className='flex flex-col gap-3 sm:flex-row sm:items-end'
                onSubmit={(event) => {
                  event.preventDefault()
                  void addPasskey()
                }}
              >
                <div className='min-w-0 flex-1 space-y-2'>
                  <Label htmlFor='passkey-name'>{t('Passkey name')}</Label>
                  <Input
                    id='passkey-name'
                    maxLength={100}
                    value={name}
                    placeholder={t('Passkey')}
                    disabled={busy}
                    onChange={(event) => setName(event.target.value)}
                  />
                </div>
                <Button type='submit' disabled={!management.supported || busy}>
                  {management.registering && (
                    <Loader2
                      className='size-4 animate-spin'
                      aria-hidden='true'
                    />
                  )}
                  {t(management.enabled ? 'Add Passkey' : 'Enable Passkey')}
                </Button>
              </form>
              {!management.supported && (
                <p className='text-muted-foreground flex items-center gap-2 text-sm'>
                  <ShieldAlert className='size-4 shrink-0' aria-hidden='true' />
                  {t('Passkey not supported on this device')}
                </p>
              )}
              {credentials.length === 0 ? (
                <p className='text-muted-foreground py-2 text-sm'>
                  {t('No Passkeys registered')}
                </p>
              ) : (
                <ul className='divide-y'>
                  {credentials.map((credential) => (
                    <li
                      key={credential.id}
                      className='flex min-w-0 flex-col gap-3 py-4 sm:flex-row sm:items-center sm:justify-between'
                    >
                      <div className='min-w-0 space-y-1'>
                        <div className='flex min-w-0 items-center gap-2'>
                          <span className='truncate font-medium'>
                            {credential.name || t('Passkey')}
                          </span>
                          {credential.backup_eligible && (
                            <StatusBadge
                              label={
                                credential.backup_state
                                  ? t('Backed up')
                                  : t('Not backed up')
                              }
                              variant='neutral'
                              copyable={false}
                            />
                          )}
                        </div>
                        <p className='text-muted-foreground text-xs'>
                          {t('Created:')} {displayTime(credential.created_at)}
                        </p>
                        <p className='text-muted-foreground text-xs'>
                          {t('Last used:')}{' '}
                          {displayTime(credential.last_used_at)}
                        </p>
                      </div>
                      <div className='flex shrink-0 gap-2'>
                        <Button
                          size='sm'
                          variant='outline'
                          disabled={busy}
                          aria-label={t('Rename Passkey {{name}}', {
                            name: credential.name,
                          })}
                          onClick={() => {
                            setRenameTarget(credential)
                            setRenameName(credential.name)
                          }}
                        >
                          {t('Rename')}
                        </Button>
                        <Button
                          size='sm'
                          variant='ghost'
                          disabled={busy}
                          aria-label={t('Remove Passkey {{name}}', {
                            name: credential.name,
                          })}
                          onClick={() => setRemoveTarget(credential)}
                        >
                          {t('Remove')}
                        </Button>
                      </div>
                    </li>
                  ))}
                </ul>
              )}
            </>
          )}
        </CardContent>
      </Card>
      <Dialog
        open={Boolean(renameTarget)}
        onOpenChange={(open) => {
          if (!open && !busy) setRenameTarget(null)
        }}
        title={t('Rename Passkey')}
        contentClassName='sm:max-w-md'
        footer={
          <>
            <Button
              variant='outline'
              disabled={busy}
              onClick={() => setRenameTarget(null)}
            >
              {t('Cancel')}
            </Button>
            <Button
              type='submit'
              form='passkey-rename-form'
              disabled={
                busy ||
                !renameName.trim() ||
                renameName.trim() === renameTarget?.name
              }
            >
              {t('Save')}
            </Button>
          </>
        }
      >
        <form
          id='passkey-rename-form'
          className='space-y-2'
          onSubmit={(event) => {
            event.preventDefault()
            void renamePasskey()
          }}
        >
          <Label htmlFor='passkey-rename-name'>{t('Passkey name')}</Label>
          <Input
            id='passkey-rename-name'
            maxLength={100}
            value={renameName}
            disabled={busy}
            onChange={(event) => setRenameName(event.target.value)}
          />
        </form>
      </Dialog>
      <ConfirmDialog
        open={Boolean(removeTarget)}
        onOpenChange={(open) => {
          if (!open && !busy) setRemoveTarget(null)
        }}
        title={t('Remove Passkey?')}
        desc={t(
          'Remove {{name}}? Other registered Passkeys will remain available.',
          { name: removeTarget?.name }
        )}
        destructive
        disabled={busy}
        handleConfirm={() => void removePasskey()}
        confirmText={t('Remove')}
      />
      <SecureVerificationDialog {...verification.dialogProps} />
    </>
  )
}
