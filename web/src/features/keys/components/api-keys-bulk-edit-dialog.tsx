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
import type { Table } from '@tanstack/react-table'
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Textarea } from '@/components/ui/textarea'
import { actorScope, useActorScope } from '@/hooks/use-actor-scope'
import { getCurrencyLabel } from '@/lib/currency'
import { parseQuotaFromDollars } from '@/lib/format'
import { useAuthStore } from '@/stores/auth-store'

import {
  patchApiKeyFields,
  TokenPatchError,
  type ApiKeyFieldPatch,
} from '../api'
import { useUserGroupOptions } from '../hooks/use-user-groups'
import type { ApiKey } from '../types'
import { ApiKeyGroupCombobox } from './api-key-group-combobox'
import { useApiKeys } from './api-keys-provider'

type Field =
  | 'group'
  | 'status'
  | 'quota'
  | 'expiry'
  | 'allow_ips'
  | 'quota_5h'
  | 'quota_1d'
  | 'quota_7d'
const labels: Record<Field, string> = {
  group: 'Group',
  status: 'Status',
  quota: 'Remaining quota',
  expiry: 'Expiration Time',
  allow_ips: 'IP whitelist',
  quota_5h: '5-hour spending limit',
  quota_1d: '24-hour spending limit',
  quota_7d: '7-day spending limit',
}

export function ApiKeysBulkEditDialog<T>({
  open,
  onOpenChange,
  table,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  table: Table<T>
}) {
  const { t } = useTranslation()
  const actor = useActorScope()
  const groups = useUserGroupOptions()
  const { triggerRefresh } = useApiKeys()
  const [selected, setSelected] = useState<Partial<Record<Field, boolean>>>({})
  const [values, setValues] = useState<Record<Field, string>>({
    group: '',
    status: '2',
    quota: '0',
    expiry: '',
    allow_ips: '',
    quota_5h: '0',
    quota_1d: '0',
    quota_7d: '0',
  })
  const [unlimited, setUnlimited] = useState(false)
  const [neverExpires, setNeverExpires] = useState(true)
  const [busy, setBusy] = useState(false)
  const [receipts, setReceipts] = useState<
    Array<{ id: number; name: string; state: string; message?: string }>
  >([])
  const [error, setError] = useState('')
  const operation = useRef<AbortController | null>(null)
  useEffect(() => () => operation.current?.abort(), [])
  useEffect(() => {
    operation.current?.abort()
    operation.current = null
    setBusy(false)
    setReceipts([])
    setSelected({})
    setError('')
    setValues({
      group: '',
      status: '2',
      quota: '0',
      expiry: '',
      allow_ips: '',
      quota_5h: '0',
      quota_1d: '0',
      quota_7d: '0',
    })
    setUnlimited(false)
    setNeverExpires(true)
  }, [open, actor])
  const setValue = (field: Field, value: string) =>
    setValues((old) => ({ ...old, [field]: value }))
  const apply = async () => {
    if (operation.current || receipts.length) return
    const patch: ApiKeyFieldPatch = {}
    try {
      if (selected.group) patch.group = values.group
      if (selected.status) patch.status = Number(values.status)
      if (selected.allow_ips) patch.allow_ips = values.allow_ips
      if (selected.expiry) {
        patch.expired_time = neverExpires
          ? -1
          : Math.floor(new Date(values.expiry).getTime() / 1000)
        if (!Number.isSafeInteger(patch.expired_time)) {
          throw new Error(t('Invalid parameters'))
        }
      }
      for (const field of [
        'quota',
        'quota_5h',
        'quota_1d',
        'quota_7d',
      ] as const) {
        if (!selected[field]) continue
        const amount = Number(values[field])
        if (!values[field].trim() || !Number.isFinite(amount) || amount < 0) {
          throw new Error(t('Invalid parameters'))
        }
        const quota = parseQuotaFromDollars(amount)
        if (!Number.isSafeInteger(quota) || quota < 0) {
          throw new Error(t('Invalid parameters'))
        }
        if (field === 'quota') {
          patch.remain_quota = quota
          patch.unlimited_quota = unlimited
        } else patch[field] = quota
      }
      if (!Object.keys(patch).length) return
    } catch (failure) {
      setError(
        failure instanceof Error ? failure.message : t('Invalid parameters')
      )
      return
    }
    const keys = table
      .getFilteredSelectedRowModel()
      .rows.map((row) => row.original as ApiKey)
    const controller = new AbortController()
    operation.current = controller
    setBusy(true)
    setError('')
    try {
      for (const key of keys) {
        if (
          controller.signal.aborted ||
          actorScope(useAuthStore.getState().auth) !== actor
        ) {
          break
        }
        let receipt: {
          id: number
          name: string
          state: string
          message?: string
        }
        try {
          await patchApiKeyFields(key.id, patch, controller.signal)
          receipt = { id: key.id, name: key.name, state: 'Updated' }
        } catch (failure) {
          const explicit =
            failure instanceof TokenPatchError && !failure.outcomeUnknown
          receipt = {
            id: key.id,
            name: key.name,
            state: explicit ? 'Failed' : 'Result unknown',
            message: failure instanceof Error ? failure.message : undefined,
          }
        }
        if (
          operation.current !== controller ||
          controller.signal.aborted ||
          actorScope(useAuthStore.getState().auth) !== actor
        ) {
          break
        }
        setReceipts((old) => [...old, receipt])
      }
    } finally {
      if (operation.current === controller) {
        operation.current = null
        setBusy(false)
        triggerRefresh()
      }
    }
  }
  const handleOpenChange = (next: boolean) => {
    if (!next) {
      operation.current?.abort()
      operation.current = null
      setBusy(false)
    }
    onOpenChange(next)
  }
  return (
    <Dialog
      open={open}
      onOpenChange={handleOpenChange}
      title={t('Edit selected API keys')}
      description={t(
        'Only checked fields are changed. Each key receives its own result; unknown writes are not retried.'
      )}
      contentClassName='sm:max-w-lg'
      footer={
        <>
          <Button variant='outline' onClick={() => handleOpenChange(false)}>
            {t('Close')}
          </Button>
          <Button
            onClick={() => void apply()}
            disabled={
              busy ||
              receipts.length > 0 ||
              !Object.values(selected).some(Boolean)
            }
          >
            {t('Apply selected fields')}
          </Button>
        </>
      }
    >
      <div className='space-y-4'>
        {(Object.keys(labels) as Field[]).map((field) => (
          <div key={field} className='space-y-2'>
            <Label className='flex items-center gap-2'>
              <Checkbox
                checked={!!selected[field]}
                disabled={busy || receipts.length > 0}
                onCheckedChange={(checked) =>
                  setSelected((old) => ({ ...old, [field]: checked }))
                }
              />
              {t(labels[field])}
              {field.includes('quota') ? ` (${getCurrencyLabel()})` : ''}
            </Label>
            {selected[field] && (
              <div className='pl-6'>
                {field === 'group' && (
                  <ApiKeyGroupCombobox
                    options={groups}
                    value={values.group}
                    disabled={busy}
                    onValueChange={(value) => setValue(field, value)}
                  />
                )}
                {field === 'status' && (
                  <Select
                    value={values.status}
                    disabled={busy}
                    onValueChange={(value) => setValue(field, value ?? '2')}
                  >
                    <SelectTrigger aria-label={t('New status')}>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value='1'>{t('Enabled')}</SelectItem>
                      <SelectItem value='2'>{t('Disabled')}</SelectItem>
                    </SelectContent>
                  </Select>
                )}
                {field === 'allow_ips' && (
                  <Textarea
                    aria-label={t('New IP whitelist')}
                    value={values[field]}
                    disabled={busy}
                    onChange={(event) => setValue(field, event.target.value)}
                  />
                )}
                {field !== 'group' &&
                  field !== 'status' &&
                  field !== 'allow_ips' && (
                    <div className='space-y-2'>
                      {field === 'quota' && (
                        <Label className='flex items-center gap-2'>
                          <Checkbox
                            checked={unlimited}
                            disabled={busy}
                            onCheckedChange={setUnlimited}
                          />
                          {t('Unlimited quota')}
                        </Label>
                      )}
                      {field === 'expiry' && (
                        <Label className='flex items-center gap-2'>
                          <Checkbox
                            checked={neverExpires}
                            disabled={busy}
                            onCheckedChange={setNeverExpires}
                          />
                          {t('Never expires')}
                        </Label>
                      )}
                      <Input
                        aria-label={t(labels[field])}
                        type={field === 'expiry' ? 'datetime-local' : 'number'}
                        min={field === 'expiry' ? undefined : 0}
                        step='any'
                        value={values[field]}
                        disabled={
                          busy ||
                          (field === 'expiry' && neverExpires) ||
                          (field === 'quota' && unlimited)
                        }
                        onChange={(event) =>
                          setValue(field, event.target.value)
                        }
                      />
                    </div>
                  )}
              </div>
            )}
          </div>
        ))}
        {error && (
          <p role='alert' className='text-destructive text-sm'>
            {error}
          </p>
        )}
        {receipts.length > 0 && (
          <ul aria-label={t('Update results')} className='space-y-2 text-sm'>
            {receipts.map((receipt) => (
              <li key={receipt.id}>
                <span className='font-medium'>
                  {receipt.name} · {t(receipt.state)}
                </span>
                {receipt.message && (
                  <p className='text-muted-foreground text-xs'>
                    {receipt.message}
                  </p>
                )}
              </li>
            ))}
          </ul>
        )}
      </div>
    </Dialog>
  )
}
