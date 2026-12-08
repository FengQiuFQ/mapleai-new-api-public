import React, { useState, useCallback, useRef, useEffect } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import useDialogState from '@/hooks/use-dialog'
import { copyToClipboard } from '@/lib/copy-to-clipboard'
import { handleServerError } from '@/lib/handle-server-error'
import { useAuthStore } from '@/stores/auth-store'

import { getApiKey } from '../api'
import { keyActorScope } from '../hooks/use-key-actor-scope'
import type { ApiKey, ApiKeysDialogType } from '../types'
import { ApiKeySecretDialog, KEY_MEMORY_TTL } from './api-key-secret-dialog'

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
  markKeyCopied: (id: number) => void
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
  const [secretDialog, setSecretDialog] = useState<{
    token: ApiKey
    resolving: boolean
  } | null>(null)
  const [created, setCreated] = useState<ApiKey[]>([])
  const expires = useRef<Record<number, number>>({})
  const memory = useRef<Record<number, string>>({})
  const pending = useRef<{
    id: number
    resolve: (value: string | null) => void
  } | null>(null)
  const requests = useRef<Partial<Record<number, Promise<string | null>>>>({})
  const activation = useRef(0)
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
      pending.current?.resolve(null)
      pending.current = null
      requests.current = {}
      memory.current = {}
      expires.current = {}
      clearTimeout(copiedTimer.current)
      clearTimeout(createdTimer.current)
      if (mounted.current) {
        setResolvedKeys({})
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
    async (id: number): Promise<string | null> => {
      if (memory.current[id] && expires.current[id] > Date.now()) {
        return memory.current[id]
      }
      if (requests.current[id]) return requests.current[id]
      const generation = activation.current
      const request = (async () => {
        setLoadingKeys((value) => ({ ...value, [id]: true }))
        try {
          const response = await getApiKey(id)
          if (!mounted.current || activation.current !== generation) return null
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
          return await new Promise<string | null>((resolve) => {
            pending.current = { id, resolve }
            setSecretDialog({ token, resolving: true })
          })
        } catch (error) {
          if (mounted.current && activation.current === generation) {
            handleServerError(error)
          }
          return null
        } finally {
          if (mounted.current && activation.current === generation) {
            delete requests.current[id]
            setLoadingKeys((value) => {
              const next = { ...value }
              delete next[id]
              return next
            })
          }
        }
      })()
      requests.current[id] = request
      return request
    },
    [t]
  )
  const resolveRealKeysBatch = useCallback(
    async (ids: number[]) => {
      const result: Record<number, string> = {}
      const generation = activation.current
      for (const id of ids) {
        const key = await resolveRealKey(id)
        if (!mounted.current || activation.current !== generation) return {}
        if (!key) break
        result[id] = key
      }
      return result
    },
    [resolveRealKey]
  )
  const manageSecret = useCallback((token: ApiKey) => {
    if (pending.current) return
    setSecretDialog({ token, resolving: false })
  }, [])
  const rememberCreatedKeys = useCallback(
    (keys: ApiKey[]) => {
      for (const key of keys) {
        if (!key.created_from_replay && key.key && !key.key.includes('*')) {
          remember(key.id, key.key)
        }
      }
      setCreated(keys)
      clearTimeout(createdTimer.current)
      createdTimer.current = setTimeout(() => setCreated([]), KEY_MEMORY_TTL)
    },
    [remember]
  )
  const markKeyCopied = useCallback((id: number) => {
    setCopiedKeyId(id)
    clearTimeout(copiedTimer.current)
    copiedTimer.current = setTimeout(() => setCopiedKeyId(null), 2000)
  }, [])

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
        markKeyCopied,
        resolveRealKey,
        resolveRealKeysBatch,
        manageSecret,
        rememberCreatedKeys,
      }}
    >
      {children}
      {secretDialog && (
        <ApiKeySecretDialog
          key={`${secretDialog.token.id}:${secretDialog.resolving}`}
          token={secretDialog.token}
          resolving={secretDialog.resolving}
          initialKey={memory.current[secretDialog.token.id]}
          expiresAt={expires.current[secretDialog.token.id]}
          onClose={closeSecret}
          onKey={remember}
          onResolved={resolved}
          onChanged={triggerRefresh}
        />
      )}
      <Dialog
        open={created.length > 0}
        onOpenChange={(isOpen) => {
          if (!isOpen) clearCreated()
        }}
        title={t('Save your API keys')}
        description={t(
          'New key plaintext is shown only now and is cleared from memory after 90 seconds.'
        )}
        contentClassName='sm:max-w-xl'
      >
        <div className='space-y-4'>
          {created.map((key) => (
            <div className='space-y-2 rounded-lg border p-3' key={key.id}>
              <p className='font-medium'>{key.name}</p>
              {key.created_from_replay ? (
                <p className='text-muted-foreground text-sm'>
                  {t(
                    'Creation was recovered. Rotate this key to receive a new secret.'
                  )}
                </p>
              ) : (
                <>
                  <Input
                    aria-label={t('Full API Key')}
                    readOnly
                    value={memory.current[key.id] ?? ''}
                    autoComplete='off'
                    className='font-mono'
                  />
                  <Button
                    variant='outline'
                    onClick={async () => {
                      const value = memory.current[key.id]
                      if (value && (await copyToClipboard(value))) {
                        toast.success(t('Copied'))
                      }
                    }}
                  >
                    {t('Copy API key')}
                  </Button>
                </>
              )}
              <Button
                variant='outline'
                onClick={() => {
                  clearCreated()
                  manageSecret(key)
                }}
              >
                {t('Key security')}
              </Button>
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
