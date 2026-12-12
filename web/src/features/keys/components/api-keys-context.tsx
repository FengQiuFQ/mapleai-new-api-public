import React, { useState, useCallback, useRef, useEffect } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import useDialogState from '@/hooks/use-dialog'
import { copyToClipboard } from '@/lib/copy-to-clipboard'
import { handleServerError } from '@/lib/handle-server-error'
import { useAuthStore } from '@/stores/auth-store'

import { getApiKey } from '../api'
import { keyActorScope } from '../hooks/use-key-actor-scope'
import type { ApiKey, ApiKeysDialogType } from '../types'
import {
  ApiKeySecretDialog,
  ApiKeyValue,
  KEY_MEMORY_TTL,
  type KeyDialogMode,
} from './api-key-secret-dialog'

type ApiKeysContextType = {
  open: ApiKeysDialogType | null
  setOpen: (value: ApiKeysDialogType | null) => void
  currentRow: ApiKey | null
  setCurrentRow: React.Dispatch<React.SetStateAction<ApiKey | null>>
  refreshTrigger: number
  triggerRefresh: () => void
  resolvedKey: string
  setResolvedKey: React.Dispatch<React.SetStateAction<string>>
  resolveRealKey: (id: number) => Promise<string | null>
  resolveRealKeysBatch: (ids: number[]) => Promise<Record<number, string>>
  resolvedKeys: Record<number, string>
  loadingKeys: Record<number, boolean>
  copiedKeyId: number | null
  previewSecret: (key: ApiKey, mode: 'copy' | 'view') => void
  manageSecret: (key: ApiKey) => void
  rememberCreatedKeys: (keys: ApiKey[]) => void
}
const ApiKeysContext = React.createContext<ApiKeysContextType | null>(null)

export function ApiKeysProvider({ children }: { children: React.ReactNode }) {
  const { t } = useTranslation()
  const [open, setOpen] = useDialogState<ApiKeysDialogType>(null)
  const [currentRow, setCurrentRow] = useState<ApiKey | null>(null)
  const [refreshTrigger, setRefreshTrigger] = useState(0)
  const [resolvedKey, setResolvedKey] = useState('')
  const [resolvedKeys, setResolvedKeys] = useState<Record<number, string>>({})
  const [loadingKeys, setLoadingKeys] = useState<Record<number, boolean>>({})
  const [copiedKeyId, setCopiedKeyId] = useState<number | null>(null)
  const [failedKeyId, setFailedKeyId] = useState<number | null>(null)
  const [secretDialog, setSecretDialog] = useState<{
    token: ApiKey
    mode: KeyDialogMode
  } | null>(null)
  const [created, setCreated] = useState<ApiKey[]>([])
  const expires = useRef<Record<number, number>>({})
  const memory = useRef<Record<number, string>>({})
  const pending = useRef<{
    id: number
    resolve: (value: string | null) => void
  } | null>(null)
  const requests = useRef<
    Partial<
      Record<
        number,
        { intent: number; resolve: boolean; result: Promise<string | null> }
      >
    >
  >({})
  const activation = useRef(0)
  const dialogRequest = useRef(0)
  const batchActive = useRef(false)
  const copyAttempt = useRef(0)
  const mounted = useRef(false)
  const copiedTimer = useRef<ReturnType<typeof setTimeout> | undefined>(
    undefined
  )
  const createdTimer = useRef<ReturnType<typeof setTimeout> | undefined>(
    undefined
  )
  const triggerRefresh = useCallback(
    () => setRefreshTrigger((value) => value + 1),
    []
  )
  const closeSecret = useCallback(() => {
    pending.current?.resolve(null)
    pending.current = null
    setSecretDialog(null)
  }, [])
  const clearCreated = useCallback(() => {
    clearTimeout(createdTimer.current)
    setCreated([])
  }, [])

  useEffect(() => {
    mounted.current = true
    function clear() {
      activation.current++
      batchActive.current = false
      pending.current?.resolve(null)
      pending.current = null
      requests.current = {}
      memory.current = {}
      expires.current = {}
      clearTimeout(copiedTimer.current)
      clearTimeout(createdTimer.current)
      if (mounted.current) {
        setResolvedKeys({})
        setCopiedKeyId(null)
        setFailedKeyId(null)
        setResolvedKey('')
        setCreated([])
        setLoadingKeys({})
        setSecretDialog(null)
        setCurrentRow(null)
        setOpen(null)
      }
    }
    const unsubscribe = useAuthStore.subscribe((state, previous) => {
      if (keyActorScope(state.auth) !== keyActorScope(previous.auth)) {
        clear()
      }
    })
    const timer = setInterval(() => {
      const now = Date.now()
      let changed = false
      for (const [id, deadline] of Object.entries(expires.current)) {
        if (deadline <= now) {
          delete expires.current[Number(id)]
          delete memory.current[Number(id)]
          changed = true
        }
      }
      if (changed) {
        setResolvedKeys({ ...memory.current })
        setResolvedKey('')
      }
    }, 1000)
    return () => {
      mounted.current = false
      unsubscribe()
      clearInterval(timer)
      clear()
    }
  }, [setOpen])

  const remember = useCallback((id: number, key: string) => {
    const full = key.startsWith('sk-') ? key : `sk-${key}`
    if (full !== memory.current[id]) {
      setCopiedKeyId((copied) => (copied === id ? null : copied))
      setFailedKeyId((failed) => (failed === id ? null : failed))
    }
    memory.current[id] = full
    expires.current[id] = Date.now() + KEY_MEMORY_TTL
    setResolvedKeys({ ...memory.current })
  }, [])
  const resolved = useCallback((key: string) => {
    const request = pending.current
    pending.current = null
    setSecretDialog(null)
    request?.resolve(key)
  }, [])
  const resolveRealKey = useCallback(
    async (
      id: number,
      mode: 'resolve' | 'view' | 'copy' = 'resolve'
    ): Promise<string | null> => {
      if (memory.current[id] && expires.current[id] > Date.now()) {
        return memory.current[id]
      }
      const existing = requests.current[id]
      if (existing && (existing.resolve || mode !== 'resolve')) {
        return existing.result
      }
      const generation = activation.current
      const intent = ++dialogRequest.current
      const request = (async () => {
        setLoadingKeys((value) => ({ ...value, [id]: true }))
        try {
          const response = await getApiKey(id)
          if (!mounted.current || activation.current !== generation) return null
          if (intent !== dialogRequest.current) return null
          if (!response.success || !response.data) {
            handleServerError(response)
            return null
          }
          if (response.data.team_id) {
            toast.info(t('Manage team keys in Teams'))
            return null
          }
          if (pending.current) return null
          const token = response.data
          if (mode !== 'resolve') {
            setSecretDialog({ token, mode })
            return null
          }
          return await new Promise<string | null>((resolve) => {
            pending.current = { id, resolve }
            setSecretDialog({ token, mode: 'resolve' })
          })
        } catch (error) {
          if (
            mounted.current &&
            activation.current === generation &&
            intent === dialogRequest.current
          ) {
            handleServerError(error)
          }
          return null
        } finally {
          if (
            mounted.current &&
            activation.current === generation &&
            requests.current[id]?.intent === intent
          ) {
            delete requests.current[id]
            setLoadingKeys((value) => {
              const next = { ...value }
              delete next[id]
              return next
            })
          }
        }
      })()
      requests.current[id] = {
        intent,
        resolve: mode === 'resolve',
        result: request,
      }
      return request
    },
    [t]
  )
  const resolveRealKeysBatch = useCallback(
    async (ids: number[]) => {
      if (batchActive.current || pending.current) return {}
      batchActive.current = true
      const result: Record<number, string> = {}
      const generation = activation.current
      try {
        for (const id of ids) {
          const key = await resolveRealKey(id)
          if (!mounted.current || activation.current !== generation) return {}
          if (!key) break
          result[id] = key
        }
        return result
      } finally {
        if (activation.current === generation) batchActive.current = false
      }
    },
    [resolveRealKey]
  )
  const manageSecret = useCallback((token: ApiKey) => {
    if (pending.current || batchActive.current) return
    dialogRequest.current++
    setSecretDialog({ token, mode: 'manage' })
  }, [])
  const rememberCreatedKeys = useCallback(
    (keys: ApiKey[]) => {
      dialogRequest.current++
      for (const key of keys) {
        if (!key.created_from_replay && key.key && !key.key.includes('*')) {
          remember(key.id, key.key)
        }
      }
      setCreated(keys.map((key) => ({ ...key, key: '' })))
      clearTimeout(createdTimer.current)
      createdTimer.current = setTimeout(() => setCreated([]), KEY_MEMORY_TTL)
    },
    [remember]
  )
  const copySecret = useCallback(async (id: number) => {
    const value = memory.current[id]
    if (!value || expires.current[id] <= Date.now()) return
    const generation = activation.current
    const attempt = ++copyAttempt.current
    const ok = await copyToClipboard(value)
    if (
      !mounted.current ||
      generation !== activation.current ||
      attempt !== copyAttempt.current ||
      value !== memory.current[id]
    ) {
      return
    }
    setFailedKeyId(ok ? null : id)
    if (!ok) {
      setCopiedKeyId(null)
      return
    }
    setCopiedKeyId(id)
    clearTimeout(copiedTimer.current)
    copiedTimer.current = setTimeout(() => setCopiedKeyId(null), 2000)
  }, [])
  const previewSecret = useCallback(
    (token: ApiKey, mode: 'copy' | 'view') => {
      if (pending.current || batchActive.current) return
      const available =
        memory.current[token.id] && expires.current[token.id] > Date.now()
      if (token.team_id && !available) {
        toast.info(t('Manage team keys in Teams'))
        return
      }
      setFailedKeyId(null)
      if (!available) {
        void resolveRealKey(token.id, mode)
        return
      }
      dialogRequest.current++
      setSecretDialog({ token, mode })
      if (mode === 'copy') void copySecret(token.id)
    },
    [copySecret, resolveRealKey, t]
  )

  return (
    <ApiKeysContext
      value={{
        open,
        setOpen,
        currentRow,
        setCurrentRow,
        refreshTrigger,
        triggerRefresh,
        resolvedKey,
        setResolvedKey,
        resolvedKeys,
        loadingKeys,
        copiedKeyId,
        previewSecret,
        resolveRealKey,
        resolveRealKeysBatch,
        manageSecret,
        rememberCreatedKeys,
      }}
    >
      {children}
      {secretDialog && (
        <ApiKeySecretDialog
          key={`${secretDialog.token.id}:${secretDialog.mode}`}
          token={secretDialog.token}
          mode={secretDialog.mode}
          initialKey={
            expires.current[secretDialog.token.id] > Date.now()
              ? memory.current[secretDialog.token.id]
              : undefined
          }
          expiresAt={
            expires.current[secretDialog.token.id] > Date.now()
              ? expires.current[secretDialog.token.id]
              : undefined
          }
          copied={copiedKeyId === secretDialog.token.id}
          failed={failedKeyId === secretDialog.token.id}
          onCopy={copySecret}
          onClose={closeSecret}
          onKey={remember}
          onResolved={resolved}
          onChanged={triggerRefresh}
        />
      )}
      <Dialog
        open={created.length > 0 && !secretDialog}
        onOpenChange={(isOpen) => {
          if (!isOpen && !secretDialog) clearCreated()
        }}
        title={t('Save your API keys')}
        description={t(
          'Keys disappear after 90 seconds. Save an encrypted copy to view them later.'
        )}
        contentClassName='sm:max-w-lg'
        headerClassName='pr-6'
      >
        <div className='divide-y'>
          {created.map((key) => (
            <div
              className='min-w-0 space-y-2 py-4 first:pt-0 last:pb-0'
              key={key.id}
            >
              <p className='truncate text-sm font-medium' title={key.name}>
                {key.name}
              </p>
              {key.created_from_replay || !resolvedKeys[key.id] ? (
                <>
                  <p className='text-muted-foreground text-sm'>
                    {t(
                      'Creation was recovered. Rotate this key to receive a new secret.'
                    )}
                  </p>
                  <Button
                    variant='outline'
                    onClick={() => {
                      clearCreated()
                      manageSecret(key)
                    }}
                  >
                    {t('Key security')}
                  </Button>
                </>
              ) : (
                <ApiKeyValue
                  value={resolvedKeys[key.id]}
                  copied={copiedKeyId === key.id}
                  failed={failedKeyId === key.id}
                  onCopy={() => void copySecret(key.id)}
                  onSave={() => {
                    if (created.length === 1) clearCreated()
                    setSecretDialog({ token: key, mode: 'save' })
                  }}
                />
              )}
            </div>
          ))}
        </div>
      </Dialog>
    </ApiKeysContext>
  )
}

// eslint-disable-next-line react-refresh/only-export-components
export const useApiKeys = () => {
  const value = React.useContext(ApiKeysContext)
  if (!value) {
    throw new Error('useApiKeys has to be used within <ApiKeysContext>')
  }
  return value
}
