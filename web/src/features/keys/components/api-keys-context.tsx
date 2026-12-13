import React, { useState, useCallback, useRef, useEffect } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import useDialogState from '@/hooks/use-dialog'
import { copyToClipboard } from '@/lib/copy-to-clipboard'
import { handleServerError } from '@/lib/handle-server-error'
import { useAuthStore } from '@/stores/auth-store'

import { fetchTokenKey } from '../api'
import { keyActorScope } from '../hooks/use-key-actor-scope'
import type { ApiKey, ApiKeysDialogType, TokenSecretEnvelope } from '../types'
import { ApiKeyRestoreDialog } from './api-key-restore-dialog'
import { ApiKeyValue } from './api-key-value'

const KEY_MEMORY_TTL = 90_000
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
  const [view, setView] = useState<{ id: number; name: string } | null>(null)
  const [created, setCreated] = useState<ApiKey[]>([])
  const [restore, setRestore] = useState<{
    id: number
    envelope?: TokenSecretEnvelope | null
  } | null>(null)
  const pending = useRef<{
    id: number
    resolve: (key: string | null) => void
  } | null>(null)
  const requests = useRef(
    new Map<
      number,
      { controller: AbortController; promise: Promise<string | null> }
    >()
  )
  const memory = useRef<Record<number, string>>({})
  const expires = useRef<Record<number, number>>({})
  const activation = useRef(0)
  const preview = useRef(0)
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
  const closeRestore = useCallback(() => {
    pending.current?.resolve(null)
    pending.current = null
    setRestore(null)
  }, [])

  useEffect(() => {
    mounted.current = true
    function clear() {
      activation.current++
      preview.current++
      pending.current?.resolve(null)
      pending.current = null
      for (const request of requests.current.values()) {
        request.controller.abort()
      }
      requests.current.clear()
      memory.current = {}
      expires.current = {}
      clearTimeout(copiedTimer.current)
      clearTimeout(createdTimer.current)
      if (mounted.current) {
        setResolvedKeys({})
        setResolvedKey('')
        setLoadingKeys({})
        setCopiedKeyId(null)
        setFailedKeyId(null)
        setCreated([])
        setView(null)
        setRestore(null)
        setCurrentRow(null)
        setOpen(null)
      }
    }
    const unsubscribe = useAuthStore.subscribe((state, previous) => {
      if (keyActorScope(state.auth) !== keyActorScope(previous.auth)) clear()
    })
    const timer = setInterval(() => {
      let changed = false
      for (const [id, deadline] of Object.entries(expires.current)) {
        if (deadline <= Date.now()) {
          delete expires.current[Number(id)]
          delete memory.current[Number(id)]
          changed = true
        }
      }
      if (changed) {
        setResolvedKeys({ ...memory.current })
        setResolvedKey('')
        setView((current) =>
          current && memory.current[current.id] ? current : null
        )
      }
    }, 1000)
    return () => {
      mounted.current = false
      unsubscribe()
      clearInterval(timer)
      clear()
    }
  }, [setOpen])

  const remember = useCallback((id: number, raw: string) => {
    const key = raw.startsWith('sk-') ? raw : `sk-${raw}`
    memory.current[id] = key
    expires.current[id] = Date.now() + KEY_MEMORY_TTL
    setResolvedKeys({ ...memory.current })
  }, [])

  const resolveRealKey = useCallback(
    async (id: number): Promise<string | null> => {
      if (memory.current[id] && expires.current[id] > Date.now()) {
        return memory.current[id]
      }
      const existing = requests.current.get(id)
      if (existing) return existing.promise
      if (pending.current) return null
      const generation = activation.current
      const controller = new AbortController()
      setLoadingKeys((value) => ({ ...value, [id]: true }))
      const promise = (async () => {
        try {
          const response = await fetchTokenKey(id, undefined, controller.signal)
          if (!mounted.current || generation !== activation.current) return null
          if (
            response.success &&
            response.data?.key &&
            !response.data.key.includes('*')
          ) {
            remember(id, response.data.key)
            return memory.current[id]
          }
          if (response.code === 'TOKEN_KEY_RESTORE_REQUIRED') {
            if (pending.current) return null
            return await new Promise<string | null>((resolve) => {
              pending.current = { id, resolve }
              setRestore({ id, envelope: response.data?.envelope })
            })
          }
          handleServerError(response)
        } catch (error) {
          if (
            mounted.current &&
            generation === activation.current &&
            !controller.signal.aborted
          ) {
            handleServerError(error)
          }
        } finally {
          if (mounted.current && generation === activation.current) {
            requests.current.delete(id)
            setLoadingKeys((value) => {
              const next = { ...value }
              delete next[id]
              return next
            })
          }
        }
        return null
      })()
      requests.current.set(id, { controller, promise })
      return promise
    },
    [remember]
  )

  const restoreKey = useCallback(
    async (id: number, key: string) => {
      const request = pending.current
      if (!request || request.id !== id) return
      const generation = activation.current
      const response = await fetchTokenKey(
        request.id,
        key,
        requests.current.get(request.id)?.controller.signal
      )
      if (
        !mounted.current ||
        generation !== activation.current ||
        pending.current !== request
      ) {
        return
      }
      if (
        !response.success ||
        !response.data?.key ||
        response.data.key.includes('*')
      ) {
        handleServerError(response)
        return
      }
      remember(request.id, response.data.key)
      pending.current = null
      setRestore(null)
      request.resolve(memory.current[request.id])
    },
    [remember]
  )

  const resolveRealKeysBatch = useCallback(
    async (ids: number[]) => {
      const result: Record<number, string> = {}
      const generation = activation.current
      for (const id of ids) {
        const key = await resolveRealKey(id)
        if (!mounted.current || generation !== activation.current) return {}
        if (!key) break
        result[id] = key
      }
      return result
    },
    [resolveRealKey]
  )

  const copySecret = useCallback(async (id: number) => {
    const key = memory.current[id]
    if (!key || expires.current[id] <= Date.now()) return
    const generation = activation.current
    const attempt = ++preview.current
    const ok = await copyToClipboard(key)
    if (
      !mounted.current ||
      generation !== activation.current ||
      attempt !== preview.current ||
      memory.current[id] !== key
    ) {
      return
    }
    setFailedKeyId(ok ? null : id)
    setCopiedKeyId(ok ? id : null)
    if (ok) {
      clearTimeout(copiedTimer.current)
      copiedTimer.current = setTimeout(() => setCopiedKeyId(null), 2000)
    } else {
      setView((current) => (current?.id === id ? current : { id, name: '' }))
    }
  }, [])

  const previewSecret = useCallback(
    (token: ApiKey, mode: 'copy' | 'view') => {
      const attempt = ++preview.current
      const generation = activation.current
      void resolveRealKey(token.id).then((key) => {
        if (
          !key ||
          !mounted.current ||
          generation !== activation.current ||
          attempt !== preview.current
        ) {
          return
        }
        setFailedKeyId(null)
        if (mode === 'copy') void copySecret(token.id)
        else setView({ id: token.id, name: token.name })
      })
    },
    [copySecret, resolveRealKey]
  )

  const rememberCreatedKeys = useCallback(
    (keys: ApiKey[]) => {
      for (const key of keys) {
        if (key.key && !key.key.includes('*')) remember(key.id, key.key)
      }
      setCreated(keys.map((key) => ({ ...key, key: '' })))
      clearTimeout(createdTimer.current)
      createdTimer.current = setTimeout(() => setCreated([]), KEY_MEMORY_TTL)
    },
    [remember]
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
        rememberCreatedKeys,
      }}
    >
      {children}
      {restore && (
        <ApiKeyRestoreDialog
          key={restore.id}
          envelope={restore.envelope}
          onRestore={(key) => restoreKey(restore.id, key)}
          onClose={closeRestore}
        />
      )}
      <Dialog
        open={Boolean(view && resolvedKeys[view.id])}
        onOpenChange={(isOpen) => {
          if (!isOpen) setView(null)
        }}
        title={t('Full API Key')}
        description={view?.name}
        contentClassName='sm:max-w-lg'
      >
        {view && (
          <ApiKeyValue
            value={resolvedKeys[view.id] ?? ''}
            copied={copiedKeyId === view.id}
            failed={failedKeyId === view.id}
            onCopy={() => void copySecret(view.id)}
          />
        )}
      </Dialog>
      <Dialog
        open={created.length > 0 && !restore}
        onOpenChange={(isOpen) => {
          if (!isOpen) setCreated([])
        }}
        title={t('Save your API keys')}
        description={t('You can copy your keys again from the API keys page.')}
        contentClassName='sm:max-w-lg'
      >
        <div className='divide-y'>
          {created.map((key) => (
            <div
              className='min-w-0 space-y-2 py-4 first:pt-0 last:pb-0'
              key={key.id}
            >
              <p className='truncate text-sm font-medium'>{key.name}</p>
              {resolvedKeys[key.id] ? (
                <ApiKeyValue
                  value={resolvedKeys[key.id]}
                  copied={copiedKeyId === key.id}
                  failed={failedKeyId === key.id}
                  onCopy={() => void copySecret(key.id)}
                />
              ) : (
                <Button
                  variant='outline'
                  onClick={() => {
                    setCreated([])
                    previewSecret(key, 'view')
                  }}
                >
                  {t('Full API Key')}
                </Button>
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
