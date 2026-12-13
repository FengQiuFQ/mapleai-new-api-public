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
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { handleServerError } from '@/lib/handle-server-error'

import { openKey } from '../lib/key-seal'
import type { TokenSecretEnvelope } from '../types'

// Only historical keys without a server-readable copy need this one-time step.
// It restores the same credential, never rotates or creates a replacement.
export function ApiKeyRestoreDialog(props: {
  envelope?: TokenSecretEnvelope | null
  onRestore: (key: string) => Promise<void>
  onClose: () => void
}) {
  const { t } = useTranslation()
  const [value, setValue] = useState('')
  const [useSavedKey, setUseSavedKey] = useState(!props.envelope)
  const [busy, setBusy] = useState(false)
  const active = useRef(true)
  useEffect(() => {
    active.current = true
    return () => {
      active.current = false
    }
  }, [])
  async function submit() {
    if (busy || !value.trim()) return
    setBusy(true)
    try {
      const key =
        !useSavedKey && props.envelope
          ? await openKey(props.envelope, value)
          : value.trim()
      if (active.current) await props.onRestore(key)
    } catch (error) {
      if (active.current) handleServerError(error)
    } finally {
      if (active.current) setBusy(false)
    }
  }
  return (
    <Dialog
      open
      title={t('Restore existing API key')}
      description={t(
        'Restore this old key once. Its value and existing connections stay unchanged.'
      )}
      onOpenChange={(open) => {
        if (!open) props.onClose()
      }}
      contentClassName='sm:max-w-md'
      footer={
        <>
          <Button variant='outline' onClick={props.onClose}>
            {t('Cancel')}
          </Button>
          <Button
            disabled={busy || !value.trim()}
            type='submit'
            form='restore-existing-key'
          >
            {t('Continue')}
          </Button>
        </>
      }
    >
      <form
        id='restore-existing-key'
        className='space-y-3'
        onSubmit={(event) => {
          event.preventDefault()
          void submit()
        }}
      >
        <Label htmlFor='restore-key-value'>
          {useSavedKey
            ? t('Saved API key')
            : t('Password for the previously saved copy')}
        </Label>
        <Input
          id='restore-key-value'
          type='password'
          autoComplete='off'
          value={value}
          onChange={(event) => setValue(event.target.value)}
          disabled={busy}
        />
        {props.envelope && !useSavedKey && (
          <Button
            type='button'
            variant='ghost'
            onClick={() => {
              setUseSavedKey(true)
              setValue('')
            }}
          >
            {t('Use my saved API key instead')}
          </Button>
        )}
      </form>
    </Dialog>
  )
}
