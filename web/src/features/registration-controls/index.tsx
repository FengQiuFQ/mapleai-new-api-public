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
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { api } from '@/lib/api'
import {
  authRequestOptions,
  authResult,
  AuthOperationError,
} from '@/lib/secure-verification'
import { useAuthStore } from '@/stores/auth-store'

import { SecureVerificationDialog } from '../auth/secure-verification/components/secure-verification-dialog'
import { useSecureVerification } from '../auth/secure-verification/hooks/use-secure-verification'
import type { VerificationOperation } from '../auth/secure-verification/types'

type Invitation = {
  id: number
  name: string
  code_prefix: string
  status: 'active' | 'revoked' | 'claimed'
  expires_at: number
  version: number
}
type Generated = { invitation: Invitation; code: string }
type Match = { id: number; username: string; email: string; subsite_id: number }

function useRegistrationAdministration() {
  const { t } = useTranslation()
  const verification = useSecureVerification()
  const cancelVerification = verification.cancel
  const activation = useAuthStore(({ auth }) =>
    [
      auth.user?.id,
      auth.user?.role,
      auth.user?.subsite_id,
      auth.session?.sid,
    ].join(':')
  )
  const actor = useAuthStore(({ auth }) => auth.user)
  const [busy, setBusy] = useState(false)
  const current = useRef({ activation, active: true, writing: false })
  current.current.activation = activation
  useEffect(() => {
    const state = current.current
    state.active = true
    state.writing = false
    setBusy(false)
    cancelVerification()
    return () => {
      state.active = false
    }
  }, [activation, cancelVerification])
  const isCurrent = useCallback(
    (identity: string) =>
      current.current.active && current.current.activation === identity,
    []
  )
  const run = async <T,>(
    operation: VerificationOperation,
    action: (proof: string) => Promise<T>
  ): Promise<T | undefined> => {
    const identity = activation
    if (current.current.writing) return undefined
    current.current.writing = true
    setBusy(true)
    try {
      const proof = await verification.requestVerification({
        ...operation,
        title: t('Confirm registration settings'),
      })
      if (!proof || !isCurrent(identity)) return undefined
      const result = await action(proof.proof_token)
      return isCurrent(identity) ? result : undefined
    } catch (error) {
      if (isCurrent(identity)) {
        toast.error(t(AuthOperationError.from(error).message))
      }
      return undefined
    } finally {
      if (isCurrent(identity)) {
        current.current.writing = false
        setBusy(false)
      }
    }
  }
  return {
    activation,
    actor,
    busy,
    run,
    isCurrent,
    dialog: <SecureVerificationDialog {...verification.dialogProps} />,
  }
}

const proofOptions = (proof: string) => ({
  ...authRequestOptions,
  headers: { 'X-Security-Proof': proof },
  singleUseAuthorization: true,
})

export function RegistrationInvitations() {
  const { t } = useTranslation()
  const admin = useRegistrationAdministration()
  const { activation, isCurrent } = admin
  const [rows, setRows] = useState<Invitation[]>([])
  const [required, setRequired] = useState(false)
  const [name, setName] = useState('')
  const [count, setCount] = useState('1')
  const [expires, setExpires] = useState('')
  const [codes, setCodes] = useState<string[]>([])
  const [editing, setEditing] = useState<Invitation | null>(null)
  const [page, setPage] = useState(1)
  const [total, setTotal] = useState(0)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const readRevision = useRef(0)
  const load = useCallback(async () => {
    const identity = activation
    const revision = ++readRevision.current
    const current = () =>
      isCurrent(identity) && revision === readRevision.current
    setLoading(true)
    try {
      const [policy, list] = await Promise.all([
        authResult<{ required: boolean }>(
          api.get(
            '/api/user/registration-invitations/policy',
            authRequestOptions
          )
        ),
        authResult<{ items: Invitation[]; total: number }>(
          api.get('/api/user/registration-invitations', {
            ...authRequestOptions,
            params: { p: page, page_size: 20 },
          })
        ),
      ])
      if (!current()) return
      setRequired(policy.required)
      setRows(list.items)
      setTotal(list.total)
      setError('')
    } catch (failure) {
      if (current()) setError(AuthOperationError.from(failure).message)
    } finally {
      if (current()) setLoading(false)
    }
  }, [activation, isCurrent, page])
  useEffect(() => {
    setCodes([])
    setEditing(null)
    setName('')
    setCount('1')
    setExpires('')
    setRows([])
    setError('')
  }, [admin.activation])
  useEffect(() => {
    void load()
  }, [load])
  const toggleRequired = async () => {
    const next = !required
    const result = await admin.run(
      {
        scope: 'admin.registration-invitation.manage',
        context: { action: 'policy', required: next },
      },
      (proof) =>
        authResult<{ required: boolean }>(
          api.put(
            '/api/user/registration-invitations/policy',
            { required: next },
            proofOptions(proof)
          )
        )
    )
    if (result) {
      setRequired(result.required)
      void load()
    }
  }
  const generate = async () => {
    const trimmed = name.trim()
    const amount = Number(count)
    const deadline = expires
      ? Math.floor(new Date(expires).getTime() / 1000)
      : 0
    if (
      !trimmed ||
      [...trimmed].length > 80 ||
      (!editing && (!Number.isInteger(amount) || amount < 1 || amount > 100)) ||
      !Number.isFinite(deadline) ||
      (deadline !== 0 && deadline <= Date.now() / 1000)
    ) {
      return
    }
    setCodes([])
    if (editing) {
      const body = {
        name: trimmed,
        status:
          editing.status === 'revoked'
            ? ('revoked' as const)
            : ('active' as const),
        expires_at: deadline,
        expected_version: editing.version,
      }
      const result = await admin.run(
        {
          scope: 'admin.registration-invitation.manage',
          context: { action: 'update', invitation_id: editing.id, ...body },
        },
        async (proof) => {
          await authResult(
            api.put(
              `/api/user/registration-invitations/${editing.id}`,
              body,
              proofOptions(proof)
            )
          )
          return true
        }
      )
      if (result) {
        setEditing(null)
        setName('')
        setExpires('')
        void load()
      }
      return
    }
    const body = { name: trimmed, count: amount, expires_at: deadline }
    const result = await admin.run(
      {
        scope: 'admin.registration-invitation.manage',
        context: { action: 'generate', ...body },
      },
      (proof) =>
        authResult<Generated[]>(
          api.post(
            '/api/user/registration-invitations',
            body,
            proofOptions(proof)
          )
        )
    )
    if (result) {
      setCodes(result.map(({ code }) => code))
      void load()
    }
  }
  const revoke = async (row: Invitation) => {
    const body = {
      name: row.name,
      status: 'revoked' as const,
      expires_at: row.expires_at,
      expected_version: row.version,
    }
    const result = await admin.run(
      {
        scope: 'admin.registration-invitation.manage',
        context: { action: 'update', invitation_id: row.id, ...body },
      },
      async (proof) => {
        await authResult(
          api.put(
            `/api/user/registration-invitations/${row.id}`,
            body,
            proofOptions(proof)
          )
        )
        return true
      }
    )
    if (result) void load()
  }
  const remove = async (row: Invitation) => {
    const result = await admin.run(
      {
        scope: 'admin.registration-invitation.manage',
        context: {
          action: 'delete',
          invitation_id: row.id,
          expected_version: row.version,
        },
      },
      async (proof) => {
        await authResult(
          api.delete(`/api/user/registration-invitations/${row.id}`, {
            ...proofOptions(proof),
            params: { expected_version: row.version },
          })
        )
        return true
      }
    )
    if (result) void load()
  }
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t('Registration invitations')}</CardTitle>
      </CardHeader>
      <CardContent className='space-y-5'>
        <div className='flex items-center justify-between gap-4'>
          <Label htmlFor='registration-invitations-required'>
            {t('Require an invitation code to register')}
          </Label>
          <Switch
            id='registration-invitations-required'
            checked={required}
            disabled={admin.busy || loading || (admin.actor?.role ?? 0) < 100}
            onCheckedChange={() => void toggleRequired()}
          />
        </div>
        <div className='grid gap-3 sm:grid-cols-3'>
          <div className='space-y-2'>
            <Label htmlFor='invitation-name'>{t('Name')}</Label>
            <Input
              id='invitation-name'
              value={name}
              onChange={(event) => setName(event.target.value)}
              maxLength={80}
              disabled={admin.busy}
            />
          </div>
          <div className='space-y-2'>
            <Label htmlFor='invitation-count'>{t('Quantity')}</Label>
            <Input
              id='invitation-count'
              type='number'
              min={1}
              max={100}
              value={count}
              onChange={(event) => setCount(event.target.value)}
              disabled={admin.busy || !!editing}
            />
          </div>
          <div className='space-y-2'>
            <Label htmlFor='invitation-expiry'>{t('Expires at')}</Label>
            <Input
              id='invitation-expiry'
              type='datetime-local'
              value={expires}
              onChange={(event) => setExpires(event.target.value)}
              disabled={admin.busy}
            />
          </div>
        </div>
        <div className='flex flex-wrap gap-2'>
          <Button
            disabled={admin.busy || !name.trim()}
            onClick={() => void generate()}
          >
            {t(editing ? 'Save' : 'Generate invitation codes')}
          </Button>
          {editing && (
            <Button
              variant='ghost'
              disabled={admin.busy}
              onClick={() => {
                setEditing(null)
                setName('')
                setExpires('')
              }}
            >
              {t('Cancel')}
            </Button>
          )}
        </div>
        {codes.length > 0 && (
          <div className='space-y-2'>
            <Label htmlFor='generated-invitation-codes'>
              {t('Save these codes now. They are shown only once.')}
            </Label>
            <Textarea
              id='generated-invitation-codes'
              readOnly
              value={codes.join('\n')}
              rows={Math.min(codes.length + 1, 8)}
            />
            <Button variant='outline' onClick={() => setCodes([])}>
              {t('Dismiss')}
            </Button>
          </div>
        )}
        {error && (
          <p role='alert' className='text-destructive text-sm'>
            {t(error)}
          </p>
        )}
        {loading && (
          <p role='status' className='text-muted-foreground text-sm'>
            {t('Loading...')}
          </p>
        )}
        {!loading && rows.length === 0 && (
          <p className='text-muted-foreground text-sm'>
            {t('No invitation codes')}
          </p>
        )}
        {!loading && rows.length > 0 && (
          <div className='divide-y'>
            {rows.map((row) => (
              <div
                key={row.id}
                className='flex flex-wrap items-center justify-between gap-3 py-3'
              >
                <div className='min-w-0'>
                  <p className='font-medium break-words'>{row.name}</p>
                  <p className='text-muted-foreground text-sm'>
                    {row.code_prefix}… · {t(row.status)} ·{' '}
                    {row.expires_at
                      ? new Date(row.expires_at * 1000).toLocaleString()
                      : t('Never expires')}
                  </p>
                </div>
                <div className='flex gap-2'>
                  {row.status !== 'claimed' && (
                    <Button
                      size='sm'
                      variant='ghost'
                      disabled={admin.busy}
                      onClick={() => {
                        setEditing(row)
                        setName(row.name)
                        setExpires(
                          row.expires_at
                            ? new Date(
                                row.expires_at * 1000 -
                                  new Date().getTimezoneOffset() * 60_000
                              )
                                .toISOString()
                                .slice(0, 16)
                            : ''
                        )
                        setCodes([])
                      }}
                    >
                      {t('Edit')}
                    </Button>
                  )}
                  {row.status === 'active' && (
                    <Button
                      size='sm'
                      variant='outline'
                      disabled={admin.busy}
                      onClick={() => void revoke(row)}
                    >
                      {t('Revoke')}
                    </Button>
                  )}
                  <Button
                    size='sm'
                    variant='ghost'
                    disabled={admin.busy}
                    onClick={() => void remove(row)}
                  >
                    {t('Delete')}
                  </Button>
                </div>
              </div>
            ))}
          </div>
        )}
        <div className='flex items-center justify-between gap-3'>
          <Button
            variant='outline'
            disabled={loading || page <= 1}
            onClick={() => setPage((value) => value - 1)}
          >
            {t('Previous')}
          </Button>
          <Button
            variant='ghost'
            disabled={loading}
            onClick={() => void load()}
          >
            {t('Refresh')}
          </Button>
          <Button
            variant='outline'
            disabled={loading || page * 20 >= total}
            onClick={() => setPage((value) => value + 1)}
          >
            {t('Next')}
          </Button>
        </div>
      </CardContent>
      {admin.dialog}
    </Card>
  )
}

export function RegistrationEmailBlacklist() {
  const { t } = useTranslation()
  const admin = useRegistrationAdministration()
  const { activation, isCurrent } = admin
  const [text, setText] = useState('')
  const [matches, setMatches] = useState<Match[]>([])
  const [selected, setSelected] = useState<number[]>([])
  const [readBusy, setReadBusy] = useState(false)
  const [error, setError] = useState('')
  const readRevision = useRef(0)
  const input = () =>
    [
      ...new Set(
        text
          .split(/\r?\n|,/)
          .map((value) => value.trim().toLowerCase())
          .filter(Boolean)
      ),
    ].sort()
  const load = useCallback(async () => {
    const identity = activation
    const revision = ++readRevision.current
    const current = () =>
      isCurrent(identity) && revision === readRevision.current
    setReadBusy(true)
    try {
      const data = await authResult<{ emails: string[] }>(
        api.get('/api/user/registration-email-blacklist', authRequestOptions)
      )
      if (current()) {
        setText(data.emails.join('\n'))
        setError('')
      }
    } catch (failure) {
      if (current()) setError(AuthOperationError.from(failure).message)
    } finally {
      if (current()) setReadBusy(false)
    }
  }, [activation, isCurrent])
  useEffect(() => {
    setText('')
    setMatches([])
    setSelected([])
    setError('')
    void load()
  }, [load])
  const save = async () => {
    const emails = input()
    const result = await admin.run(
      {
        scope: 'admin.email-blacklist.manage',
        context: { action: 'policy', emails },
      },
      (proof) =>
        authResult<{ emails: string[] }>(
          api.put(
            '/api/user/registration-email-blacklist',
            { emails },
            proofOptions(proof)
          )
        )
    )
    if (result) {
      setText(result.emails.join('\n'))
      setMatches([])
      setSelected([])
      toast.success(t('Saved successfully'))
    }
  }
  const find = async () => {
    const identity = admin.activation
    const revision = ++readRevision.current
    const current = () =>
      admin.isCurrent(identity) && revision === readRevision.current
    setReadBusy(true)
    setMatches([])
    setSelected([])
    try {
      const result = await authResult<{ items: Match[] }>(
        api.post(
          '/api/user/registration-email-blacklist/matches',
          { emails: input() },
          authRequestOptions
        )
      )
      if (current()) {
        setMatches(result.items)
        setError('')
      }
    } catch (failure) {
      if (current()) setError(AuthOperationError.from(failure).message)
    } finally {
      if (current()) setReadBusy(false)
    }
  }
  const disable = async () => {
    const ids = [...selected].sort((a, b) => a - b)
    if (ids.length === 0) return
    const result = await admin.run(
      {
        scope: 'admin.email-blacklist.manage',
        context: { action: 'disable', user_ids: ids },
      },
      (proof) =>
        authResult<{ affected: number; cache_warning: boolean }>(
          api.post(
            '/api/user/registration-email-blacklist/disable',
            { user_ids: ids },
            proofOptions(proof)
          )
        )
    )
    if (result) {
      if (result.cache_warning) {
        toast.warning(
          t(
            'Accounts were disabled. Authentication cache update needs attention.'
          )
        )
      } else toast.success(t('Accounts disabled'))
      setMatches((rows) => rows.filter((row) => !ids.includes(row.id)))
      setSelected([])
    }
  }
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t('Registration email blacklist')}</CardTitle>
      </CardHeader>
      <CardContent className='space-y-4'>
        <div className='space-y-2'>
          <Label htmlFor='registration-email-blacklist'>
            {t('One email address per line')}
          </Label>
          <Textarea
            id='registration-email-blacklist'
            rows={8}
            value={text}
            disabled={admin.busy || readBusy}
            onChange={(event) => {
              setText(event.target.value)
              setMatches([])
              setSelected([])
            }}
          />
          <p className='text-muted-foreground text-sm'>
            {t(
              'Exact email matches only. Existing accounts are reviewed separately.'
            )}
          </p>
        </div>
        {error && (
          <p role='alert' className='text-destructive text-sm'>
            {t(error)}
          </p>
        )}
        <div className='flex flex-wrap gap-2'>
          <Button
            disabled={admin.busy || readBusy || (admin.actor?.role ?? 0) < 100}
            onClick={() => void save()}
          >
            {t('Save')}
          </Button>
          <Button
            variant='outline'
            disabled={admin.busy || readBusy || input().length === 0}
            onClick={() => void find()}
          >
            {t('Find matching accounts')}
          </Button>
          <Button
            variant='ghost'
            disabled={admin.busy || readBusy}
            onClick={() => void load()}
          >
            {t('Refresh')}
          </Button>
        </div>
        {matches.length > 0 && (
          <div className='space-y-3'>
            <p className='text-muted-foreground text-sm'>
              {t('Select the accounts to disable after reviewing the matches.')}
            </p>
            {matches.map((row) => (
              <Label
                key={row.id}
                className='flex items-center gap-3 rounded-md border p-3'
              >
                <Checkbox
                  checked={selected.includes(row.id)}
                  disabled={admin.busy}
                  onCheckedChange={(checked) =>
                    setSelected((items) =>
                      checked === true
                        ? [...items, row.id]
                        : items.filter((id) => id !== row.id)
                    )
                  }
                />
                <span className='min-w-0 break-all'>
                  {row.username} · {row.email}
                </span>
              </Label>
            ))}
            <Button
              variant='destructive'
              disabled={admin.busy || selected.length === 0}
              onClick={() => void disable()}
            >
              {t('Disable selected accounts')}
            </Button>
          </div>
        )}
      </CardContent>
      {admin.dialog}
    </Card>
  )
}
