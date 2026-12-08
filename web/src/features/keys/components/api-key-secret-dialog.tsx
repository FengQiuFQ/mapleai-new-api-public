import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { CopyButton } from '@/components/copy-button'
import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { SecureVerificationDialog } from '@/features/auth/secure-verification/components/secure-verification-dialog'
import { handleServerError } from '@/lib/handle-server-error'
import { useAuthStore } from '@/stores/auth-store'

import { getApiKey } from '../api'
import { keyActorScope } from '../hooks/use-key-actor-scope'
import { useKeySecretOperation } from '../hooks/use-key-secret-operation'
import { openKey, sealKey } from '../lib/key-seal'
import type { ApiKey, TokenSecretEnvelope } from '../types'

export const KEY_MEMORY_TTL = 90_000

export function ApiKeySecretDialog(props: {
  token: ApiKey
  initialKey?: string
  expiresAt?: number
  resolving?: boolean
  onClose: () => void
  onKey: (id: number, key: string) => void
  onResolved: (key: string) => void
  onChanged: () => void
}) {
  const { t } = useTranslation()
  const operation = useKeySecretOperation()
  const [token, setToken] = useState(props.token)
  const [plaintext, setPlaintext] = useState(props.initialKey ?? '')
  const [localExpiresAt, setLocalExpiresAt] = useState(
    () => props.expiresAt ?? Date.now() + KEY_MEMORY_TTL
  )
  const [password, setPassword] = useState('')
  const [confirmation, setConfirmation] = useState('')
  const [working, setWorking] = useState(false)
  const [confirmAction, setConfirmAction] = useState<
    'rotate' | 'delete' | null
  >(null)
  const activation = useRef(0)
  const active = useRef(true)
  const { cancel } = operation
  const close = props.onClose
  const invalidate = useCallback(() => {
    activation.current++
  }, [])
  useEffect(() => {
    active.current = true
    const unsubscribe = useAuthStore.subscribe((state, previous) => {
      if (keyActorScope(state.auth) !== keyActorScope(previous.auth)) {
        activation.current++
        cancel()
        setPlaintext('')
        setPassword('')
        setConfirmation('')
        close()
      }
    })
    return () => {
      active.current = false
      invalidate()
      cancel()
      unsubscribe()
    }
  }, [cancel, close, invalidate])

  useEffect(() => {
    const timer = setTimeout(
      close,
      Math.max(
        0,
        Math.min(localExpiresAt, props.expiresAt ?? localExpiresAt) - Date.now()
      )
    )
    return () => clearTimeout(timer)
  }, [close, localExpiresAt, props.expiresAt])

  const accept = (key: string) => {
    setLocalExpiresAt(Date.now() + KEY_MEMORY_TTL)
    const full = key.startsWith('sk-') ? key : `sk-${key}`
    props.onKey(token.id, full)
    setPlaintext(full)
    if (props.resolving) props.onResolved(full)
  }
  async function refresh(generation: number) {
    props.onChanged()
    if (props.resolving) return
    const result = await getApiKey(token.id)
    if (
      active.current &&
      activation.current === generation &&
      result.success &&
      result.data
    ) {
      setToken(result.data)
    }
  }
  async function perform(
    action: 'read' | 'seal' | 'rotate' | 'delete' | 'claim'
  ) {
    if (working) return
    const generation = ++activation.current
    setWorking(true)
    setConfirmAction(null)
    try {
      if (action === 'read') {
        const result = await operation.run<TokenSecretEnvelope>(
          token.id,
          action
        )
        if (!result || !active.current || activation.current !== generation) {
          return
        }
        const opened = await openKey(result.data, password)
        if (active.current && activation.current === generation) accept(opened)
      } else if (action === 'seal') {
        if (password.length < 12 || password !== confirmation) {
          toast.error(
            t('Use matching sealing passwords of at least 12 characters')
          )
          return
        }
        const envelope = await sealKey(plaintext, password)
        if (!active.current || activation.current !== generation) return
        const result = await operation.run<null>(token.id, action, envelope)
        if (!result || !active.current || activation.current !== generation) {
          return
        }
        toast.success(t('Encrypted key saved'))
        await refresh(generation)
      } else if (action === 'rotate') {
        const result = await operation.run<ApiKey>(token.id, action)
        if (!result || !active.current || activation.current !== generation) {
          return
        }
        setToken(result.data)
        accept(result.data.key)
        props.onChanged()
        toast.success(t('Key rotated. Save the new key now.'))
      } else if (action === 'claim') {
        const result = await operation.run<{ key: string }>(token.id, action)
        if (!result || !active.current || activation.current !== generation) {
          return
        }
        accept(result.data.key)
        await refresh(generation)
      } else {
        const result = await operation.run<null>(token.id, action)
        if (!result || !active.current || activation.current !== generation) {
          return
        }
        toast.success(t('Encrypted key removed'))
        await refresh(generation)
      }
    } catch (error) {
      if (active.current && activation.current === generation) {
        handleServerError(error)
      }
    } finally {
      if (active.current && activation.current === generation) {
        setPassword('')
        setConfirmation('')
        setWorking(false)
      }
    }
  }
  return (
    <>
      <Dialog
        open
        onOpenChange={(open) => {
          if (!open) props.onClose()
        }}
        title={t('Key security')}
        description={token.name}
        contentClassName='sm:max-w-lg'
      >
        <div className='space-y-4' aria-busy={working}>
          <p className='text-muted-foreground text-sm'>
            {t(
              'Plaintext is kept in memory for 90 seconds. Save it before closing. The server stores a hash and optional encrypted envelope.'
            )}
          </p>
          {plaintext ? (
            <div className='space-y-2'>
              <Label htmlFor='key-plaintext'>{t('Full API Key')}</Label>
              <Input
                id='key-plaintext'
                value={plaintext}
                readOnly
                autoComplete='off'
                className='font-mono'
              />
              <CopyButton
                value={plaintext}
                variant='outline'
                size='default'
                aria-label={t('Copy API key')}
              >
                {t('Copy API key')}
              </CopyButton>
            </div>
          ) : (
            <>
              {token.has_sealed_secret ? (
                <div className='space-y-2'>
                  <Label htmlFor='key-open-password'>
                    {t('Local sealing password')}
                  </Label>
                  <Input
                    id='key-open-password'
                    type='password'
                    autoComplete='off'
                    value={password}
                    onChange={(e) => setPassword(e.target.value)}
                    disabled={working}
                  />
                  <Button
                    disabled={!password || working}
                    onClick={() => void perform('read')}
                  >
                    {t('Unlock saved key')}
                  </Button>
                </div>
              ) : (
                <p className='text-sm'>
                  {t(
                    'Only the key hash is stored. Use your saved copy or rotate this key to get a new secret.'
                  )}
                </p>
              )}
              {token.legacy_key_available && (
                <Button
                  variant='outline'
                  disabled={working}
                  onClick={() => void perform('claim')}
                >
                  {t('Claim existing key once')}
                </Button>
              )}
            </>
          )}
          {plaintext && (
            <div className='space-y-3 rounded-lg border p-4'>
              <p className='text-sm'>
                {t(
                  'Save an encrypted copy for later use. Its sealing password stays in your browser and is separate from sign-in verification.'
                )}
              </p>
              <div className='space-y-2'>
                <Label htmlFor='key-seal-password'>
                  {t('Local sealing password')}
                </Label>
                <Input
                  id='key-seal-password'
                  type='password'
                  autoComplete='new-password'
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                  disabled={working}
                />
              </div>
              <div className='space-y-2'>
                <Label htmlFor='key-seal-confirm'>
                  {t('Confirm sealing password')}
                </Label>
                <Input
                  id='key-seal-confirm'
                  type='password'
                  autoComplete='new-password'
                  value={confirmation}
                  onChange={(e) => setConfirmation(e.target.value)}
                  disabled={working}
                />
              </div>
              <Button
                disabled={
                  working || password.length < 12 || password !== confirmation
                }
                onClick={() => void perform('seal')}
              >
                {t('Save encrypted key')}
              </Button>
            </div>
          )}
          {token.has_sealed_secret && (
            <Button
              variant='outline'
              disabled={working}
              onClick={() => setConfirmAction('delete')}
            >
              {t('Remove encrypted copy')}
            </Button>
          )}
          <div className='border-t pt-4'>
            <Button
              variant='destructive'
              disabled={working}
              onClick={() => setConfirmAction('rotate')}
            >
              {t('Rotate key')}
            </Button>
          </div>
        </div>
      </Dialog>
      <ConfirmDialog
        open={confirmAction !== null}
        onOpenChange={(open) => {
          if (!open) setConfirmAction(null)
        }}
        title={t(
          confirmAction === 'rotate' ? 'Rotate key' : 'Remove encrypted copy'
        )}
        desc={t(
          confirmAction === 'rotate'
            ? 'The old key stops working and its encrypted copy is deleted. Save the new key immediately.'
            : 'This removes the saved encrypted copy. The API key continues working; keep your own copy.'
        )}
        handleConfirm={() => {
          if (confirmAction) void perform(confirmAction)
        }}
      />
      <SecureVerificationDialog {...operation.dialogProps} />
    </>
  )
}
