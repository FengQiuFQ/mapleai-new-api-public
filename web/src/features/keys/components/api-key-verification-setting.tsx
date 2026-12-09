import { useQuery } from '@tanstack/react-query'
import { useId } from 'react'
import { useTranslation } from 'react-i18next'

import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { SecureVerificationDialog } from '@/features/auth/secure-verification/components/secure-verification-dialog'
import { handleServerError } from '@/lib/handle-server-error'

import { getTokenVerification } from '../api'
import { useKeySecretOperation } from '../hooks/use-key-secret-operation'
import type { TokenVerificationMode } from '../types'

export function ApiKeyVerificationSetting() {
  const { t } = useTranslation()
  const id = useId()
  const operation = useKeySecretOperation()
  const query = useQuery({
    queryKey: ['token-create-verification'],
    queryFn: getTokenVerification,
    staleTime: 0,
  })
  const state = query.data
  async function change(mode: TokenVerificationMode) {
    if (!state || operation.busy || mode === state.mode) return
    try {
      const result = await operation.changePreference(state, mode)
      if (result) await query.refetch()
    } catch (error) {
      handleServerError(error)
      await query.refetch()
    }
  }
  return (
    <div className='space-y-2'>
      <Label htmlFor={id}>{t('Verify when creating or rotating keys')}</Label>
      <Select
        value={state?.mode ?? 'auto'}
        onValueChange={(mode) => {
          if (mode) void change(mode as TokenVerificationMode)
        }}
        disabled={!state || operation.busy || query.isFetching}
      >
        <SelectTrigger id={id} className='w-full'>
          <SelectValue>
            {state?.mode === 'on' && t('Always verify')}
            {state?.mode === 'off' && t('Do not verify key creation')}
            {(!state || state.mode === 'auto') && t('Automatic')}
          </SelectValue>
        </SelectTrigger>
        <SelectContent>
          <SelectItem value='auto'>{t('Automatic')}</SelectItem>
          <SelectItem value='on' disabled={!state?.configurable}>
            {t('Always verify')}
          </SelectItem>
          <SelectItem value='off' disabled={!state?.configurable}>
            {t('Do not verify key creation')}
          </SelectItem>
        </SelectContent>
      </Select>
      <p className='text-muted-foreground text-xs'>
        {state?.configurable
          ? t(
              'Automatic uses your available password, two-factor authentication or passkey. Lowering protection requires verification.'
            )
          : t(
              'Add a password, two-factor authentication or passkey to configure key creation verification.'
            )}
      </p>
      <SecureVerificationDialog {...operation.dialogProps} />
    </div>
  )
}
