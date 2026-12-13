import { useCallback, useEffect, useRef, useState } from 'react'

import { useSecureVerification } from '@/features/auth/secure-verification/hooks/use-secure-verification'
import type {
  VerificationOperation,
  VerificationMethod,
} from '@/features/auth/secure-verification/types'
import { useAuthStore } from '@/stores/auth-store'

import {
  issueApiKey,
  performTokenSecret,
  prepareTokenIssuance,
  prepareTokenSecret,
  setTokenVerification,
} from '../api'
import type {
  ApiKey,
  ApiKeyFormData,
  TokenSecretAction,
  TokenVerificationMode,
  TokenVerificationState,
} from '../types'
import { keyActorScope } from './use-key-actor-scope'

export function useKeySecretOperation() {
  const verification = useSecureVerification()
  const cancelVerification = verification.cancel
  const current = useRef<AbortController | null>(null)
  const mounted = useRef(false)
  const [busy, setBusy] = useState(false)
  const cancel = useCallback(() => {
    const attempt = current.current
    current.current = null
    attempt?.abort()
    cancelVerification()
    if (mounted.current) setBusy(false)
  }, [cancelVerification])

  useEffect(() => {
    mounted.current = true
    const unsubscribe = useAuthStore.subscribe((state, previous) => {
      if (keyActorScope(state.auth) !== keyActorScope(previous.auth)) {
        cancel()
      }
    })
    return () => {
      mounted.current = false
      unsubscribe()
      cancel()
    }
  }, [cancel])

  async function execute<T>(
    prepare: (signal: AbortSignal) => Promise<{
      operation: VerificationOperation
      required?: boolean
      required_method?: VerificationMethod
    }>,
    submit: (proof: string | undefined, signal: AbortSignal) => Promise<T>
  ): Promise<{ data: T } | null> {
    if (!mounted.current || current.current) return null
    const attempt = new AbortController()
    current.current = attempt
    setBusy(true)
    try {
      const prepared = await prepare(attempt.signal)
      if (!mounted.current || current.current !== attempt) return null
      const proof =
        prepared.required === false
          ? undefined
          : await verification.requestVerification({
              ...prepared.operation,
              requiredMethod: prepared.required_method,
            })
      if (
        (prepared.required !== false && !proof) ||
        !mounted.current ||
        current.current !== attempt
      ) {
        return null
      }
      if (
        prepared.required_method &&
        proof?.method !== prepared.required_method
      ) {
        throw new Error(
          'Use the verification method selected when this key was sealed'
        )
      }
      const data = await submit(proof?.proof_token, attempt.signal)
      return mounted.current && current.current === attempt ? { data } : null
    } finally {
      if (current.current === attempt) {
        current.current = null
        if (mounted.current) setBusy(false)
      }
    }
  }
  async function run<T>(
    id: number,
    action: TokenSecretAction,
    payload: unknown = {}
  ): Promise<{ data: T } | null> {
    let body = JSON.stringify(payload)
    try {
      return await execute(
        async (signal) => {
          if (action !== 'rotate') {
            return prepareTokenSecret(id, action, body, signal)
          }
          const prepared = await prepareTokenIssuance(
            'rotate',
            id,
            body,
            signal
          )
          return {
            operation: prepared.operation,
            required: prepared.state.required,
          }
        },
        (proof, signal) =>
          performTokenSecret<T>(id, action, body, proof, signal)
      )
    } finally {
      body = ''
    }
  }
  async function create(
    payload: ApiKeyFormData
  ): Promise<{ data: ApiKey } | null> {
    if (!mounted.current || current.current) return null
    const attempt = new AbortController()
    current.current = attempt
    setBusy(true)
    let body = JSON.stringify(payload)
    try {
      const data = await issueApiKey(body, undefined, attempt.signal)
      return mounted.current && current.current === attempt ? { data } : null
    } finally {
      body = ''
      if (current.current === attempt) {
        current.current = null
        if (mounted.current) setBusy(false)
      }
    }
  }
  function changePreference(
    state: TokenVerificationState,
    mode: TokenVerificationMode
  ) {
    const payload = { mode, expected_version: state.version }
    const strength = { off: 0, auto: 1, on: 2 }
    return execute(
      async () => ({
        operation: { scope: 'token.create.preference', context: payload },
        required: state.configurable && strength[mode] < strength[state.mode],
      }),
      (proof, signal) => setTokenVerification(payload, proof, signal)
    )
  }
  return {
    run,
    create,
    changePreference,
    cancel,
    busy,
    dialogProps: verification.dialogProps,
  }
}
