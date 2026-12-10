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
import { useQueryClient } from '@tanstack/react-query'
import { useCallback, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { CopyButton } from '@/components/copy-button'
import { Dialog } from '@/components/dialog'
import {
  SecureVerificationDialog,
  useSecureVerification,
} from '@/features/auth/secure-verification'
import { handleServerError } from '@/lib/handle-server-error'

import { prepareSubsiteAction, subsiteWrite, type SubsiteAction } from '../api'
import {
  SubsiteActionForm,
  type SubsiteFormAction,
} from '../components/action-form'
import { useOperationLifetime } from './use-operation-lifetime'

export function useSubsiteAction() {
  const { t } = useTranslation()
  const client = useQueryClient()
  const verification = useSecureVerification()
  const cancelVerification = verification.cancel
  const [form, setForm] = useState<SubsiteFormAction | null>(null)
  const [confirm, setConfirm] = useState<SubsiteAction | null>(null)
  const [codes, setCodes] = useState<string[]>([])
  const [busy, setBusy] = useState(false)
  const running = useRef<AbortController | null>(null)
  const cancel = useCallback(() => {
    running.current?.abort()
    running.current = null
    cancelVerification()
  }, [cancelVerification])
  const lifetime = useOperationLifetime(cancel, () => {
    setForm(null)
    setConfirm(null)
    setCodes([])
    setBusy(false)
  })
  // Sensitive form values and one-time codes never enter the mutation cache.
  const run = async (
    action: SubsiteAction,
    onDispatch?: () => void
  ): Promise<boolean> => {
    if (running.current || !lifetime.mounted.current) return false
    const isCurrent = lifetime.capture()
    const controller = new AbortController()
    running.current = controller
    setBusy(true)
    try {
      const prepared = await prepareSubsiteAction(action.body)
      if (!isCurrent()) return false
      let proof: string | undefined
      if (action.authorization) {
        const granted = await verification.requestVerification({
          scope: 'subsite.manage',
          context: { ...action.authorization, digest: prepared.digest },
        })
        if (!granted || !isCurrent()) return false
        proof = granted.proof_token
      }
      onDispatch?.()
      const response = await subsiteWrite<{
        codes?: string[]
        idempotent_replay?: boolean
      }>(action, prepared.wire, proof, controller.signal)
      if (!isCurrent()) return false
      if (response?.codes?.length) setCodes(response.codes)
      if (response?.idempotent_replay) {
        toast.info(
          t(
            'This request was already committed. One-time secrets are not shown again.'
          )
        )
      } else {
        toast.success(t(action.successMessage ?? 'Changes saved'))
      }
      void client.invalidateQueries({ queryKey: ['subsites'] })
      void client.invalidateQueries({ queryKey: ['user'] })
      return true
    } catch (error) {
      if (isCurrent()) handleServerError(error)
      return false
    } finally {
      if (running.current === controller) {
        running.current = null
        if (isCurrent()) setBusy(false)
      }
    }
  }
  return {
    run,
    open: setForm,
    confirm: setConfirm,
    busy,
    dialogs: (
      <>
        {form && (
          <SubsiteActionForm
            key={form.title}
            action={form}
            busy={busy}
            onClose={() => setForm(null)}
            onSubmit={run}
          />
        )}
        <ConfirmDialog
          open={confirm !== null}
          onOpenChange={(open) => {
            if (!open && !busy) setConfirm(null)
          }}
          title={t('Confirm changes')}
          desc={t('This action changes the selected subsite resource.')}
          destructive
          isLoading={busy}
          handleConfirm={async () => {
            if (confirm && (await run(confirm))) setConfirm(null)
          }}
        />
        <Dialog
          open={codes.length > 0}
          onOpenChange={(open) => {
            if (!open) setCodes([])
          }}
          title={t('Save your redemption codes')}
          description={t(
            'These codes are displayed once. Save them before closing this dialog.'
          )}
        >
          <div className='flex items-start gap-2'>
            <pre className='min-w-0 flex-1 overflow-auto rounded-md border p-3 text-xs'>
              {codes.join('\n')}
            </pre>
            <CopyButton value={codes.join('\n')} />
          </div>
        </Dialog>
        <SecureVerificationDialog {...verification.dialogProps} />
      </>
    ),
  }
}
