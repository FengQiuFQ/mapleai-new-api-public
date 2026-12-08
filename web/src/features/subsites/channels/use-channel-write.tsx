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

import {
  SecureVerificationDialog,
  useSecureVerification,
} from '@/features/auth/secure-verification'
import { getServerErrorMessage } from '@/lib/server-error-message'

import { prepareSubsiteAction, subsiteWrite, type SubsiteAction } from '../api'
import { useOperationLifetime } from '../hooks/use-operation-lifetime'

// Connection credentials stay in this component's lifetime, never mutation caches.
export function useChannelWrite() {
  const { t } = useTranslation()
  const client = useQueryClient()
  const verification = useSecureVerification()
  const cancelVerification = verification.cancel
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const running = useRef<AbortController | null>(null)
  const cancel = useCallback(() => {
    running.current?.abort()
    running.current = null
    cancelVerification()
  }, [cancelVerification])
  const lifetime = useOperationLifetime(cancel, () => {
    setBusy(false)
    setError(null)
  })

  const run = async (action: SubsiteAction): Promise<boolean> => {
    if (running.current || !lifetime.mounted.current) return false
    const isCurrent = lifetime.capture()
    const controller = new AbortController()
    running.current = controller
    setBusy(true)
    setError(null)
    try {
      const prepared = await prepareSubsiteAction(action.body)
      if (!isCurrent() || !action.authorization) return false
      const granted = await verification.requestVerification({
        scope: 'subsite.manage',
        context: { ...action.authorization, digest: prepared.digest },
      })
      if (!granted || !isCurrent()) return false
      await subsiteWrite(
        action,
        prepared.wire,
        granted.proof_token,
        controller.signal
      )
      if (!isCurrent()) return false
      void client.invalidateQueries({ queryKey: ['subsites'] })
      toast.success(t('Changes saved'))
      return true
    } catch (failure) {
      if (isCurrent()) {
        setError(
          getServerErrorMessage(
            failure,
            t('Self-operated channel operation failed')
          )
        )
      }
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
    busy,
    error,
    dialogs: <SecureVerificationDialog {...verification.dialogProps} />,
  }
}
