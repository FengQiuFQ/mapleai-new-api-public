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
import { useCallback, useEffect, useRef, useState } from 'react'

import {
  DIALOG_DRAFT_PREFIX,
  dialogDraftStorage,
} from '@/lib/dialog-draft-storage'
import {
  useAuthStore,
  type AuthUser,
  type LoginSession,
} from '@/stores/auth-store'

function draftIdentity(auth: {
  user: Pick<AuthUser, 'id' | 'subsite_id'> | null
  session: Pick<LoginSession, 'sid'> | null
}): string | undefined {
  if (!auth.user) return undefined
  return `${auth.user.id}:${auth.user.subsite_id ?? 0}:${encodeURIComponent(auth.session?.sid ?? '')}`
}

type DraftValue = string | number | boolean | null
type DraftFields = Record<string, DraftValue>

type DialogDraftOptions<T extends object> = {
  key: string
  open: boolean
  values: T
  /** Only explicitly listed non-sensitive scalar fields enter storage. */
  fields: readonly (keyof T & string)[]
  onRestore: (values: Partial<T>) => void
  signature?: string | number | null
  enabled?: boolean
}

function remove(key: string | undefined): void {
  if (!key) return
  try {
    dialogDraftStorage()?.removeItem(key)
  } catch {
    // Storage availability must not block the form.
  }
}

function pickFields<T extends object>(
  values: T,
  fields: readonly (keyof T & string)[]
): DraftFields {
  const result: DraftFields = {}
  for (const field of fields) {
    const value: unknown = values[field]
    if (
      value === null ||
      typeof value === 'string' ||
      typeof value === 'boolean' ||
      (typeof value === 'number' && Number.isFinite(value))
    ) {
      result[field] = value
    }
  }
  return result
}

/** Recover an accidentally closed form within the current user's browser tab. */
export function useDialogDraft<T extends object>({
  key,
  open,
  values,
  fields,
  onRestore,
  signature = null,
  enabled = true,
}: DialogDraftOptions<T>) {
  const actorScope = useAuthStore((state) => draftIdentity(state.auth))
  const storageKey =
    actorScope === undefined
      ? undefined
      : `${DIALOG_DRAFT_PREFIX}${actorScope}:${key}`
  const signatureText = signature === null ? null : String(signature)
  const [restored, setRestored] = useState(false)
  const submitted = useRef(false)
  const baseline = useRef<string | null>(null)
  const lastOpen = useRef<{
    key: string | undefined
    actorScope: string | undefined
    signature: string | null
    fields: DraftFields
  } | null>(null)
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  const options = useRef({ fields, onRestore })
  options.current = { fields, onRestore }
  const enabledRef = useRef(enabled)
  enabledRef.current = enabled
  const serialized = JSON.stringify(pickFields(values, fields))
  if (open) {
    lastOpen.current = {
      key: storageKey,
      actorScope,
      signature: signatureText,
      fields: JSON.parse(serialized) as DraftFields,
    }
  }

  const cancel = useCallback(() => {
    clearTimeout(timer.current)
    timer.current = undefined
  }, [])

  const write = useCallback(() => {
    const draft = lastOpen.current
    if (
      !draft?.key ||
      !enabledRef.current ||
      submitted.current ||
      draft.actorScope !== draftIdentity(useAuthStore.getState().auth)
    ) {
      return
    }
    if (baseline.current === JSON.stringify(draft.fields)) {
      remove(draft.key)
      return
    }
    try {
      dialogDraftStorage()?.setItem(
        draft.key,
        JSON.stringify({ signature: draft.signature, fields: draft.fields })
      )
    } catch {
      // Quota failures leave form submission available.
    }
  }, [])

  useEffect(
    () => () => {
      cancel()
      write()
    },
    [cancel, write]
  )

  useEffect(() => {
    cancel()
    if (!enabled) {
      remove(storageKey)
      setRestored(false)
      return
    }
    if (!open) {
      if (lastOpen.current?.key === storageKey) write()
      return
    }
    submitted.current = false
    baseline.current = serialized
    setRestored(false)
    if (!storageKey) return
    try {
      const raw = dialogDraftStorage()?.getItem(storageKey)
      if (!raw) return
      const draft = JSON.parse(raw) as { signature?: unknown; fields?: unknown }
      if (
        draft.signature !== signatureText ||
        !draft.fields ||
        typeof draft.fields !== 'object' ||
        Array.isArray(draft.fields)
      ) {
        remove(storageKey)
        return
      }
      const clean = pickFields(draft.fields as T, options.current.fields)
      if (!Object.keys(clean).length) {
        remove(storageKey)
        return
      }
      options.current.onRestore(clean as Partial<T>)
      setRestored(true)
    } catch {
      remove(storageKey)
    }
    return cancel
    // Capture values only at the open/identity/version boundary.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, enabled, storageKey, signatureText, cancel, write])

  useEffect(() => {
    cancel()
    if (
      !open ||
      !enabled ||
      submitted.current ||
      serialized === baseline.current
    ) {
      return
    }
    timer.current = setTimeout(write, 300)
    return cancel
  }, [serialized, open, enabled, cancel, write])

  useEffect(() => {
    if (!open || !enabled) return
    const flush = () => {
      cancel()
      write()
    }
    window.addEventListener('beforeunload', flush)
    window.addEventListener('maple:before-reload', flush)
    return () => {
      window.removeEventListener('beforeunload', flush)
      window.removeEventListener('maple:before-reload', flush)
    }
  }, [open, enabled, cancel, write])

  const discard = useCallback(
    (resetValues: T) => {
      cancel()
      remove(storageKey)
      baseline.current = JSON.stringify(
        pickFields(resetValues, options.current.fields)
      )
      const draft = lastOpen.current
      if (draft && draft.key === storageKey) {
        draft.fields = pickFields(resetValues, options.current.fields)
      }
      setRestored(false)
    },
    [cancel, storageKey]
  )

  const markSubmitted = useCallback(() => {
    submitted.current = true
    cancel()
    remove(storageKey)
    setRestored(false)
  }, [cancel, storageKey])

  return { restored, discard, markSubmitted }
}
