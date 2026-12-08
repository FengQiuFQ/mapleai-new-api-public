import { useQuery, useQueryClient } from '@tanstack/react-query'
import axios from 'axios'
import { CircleCheck, Crown, Pause, ShieldCheck, UserRound } from 'lucide-react'
import { useCallback, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { CopyButton } from '@/components/copy-button'
import { StaticDataTable } from '@/components/data-table'
import { Dialog } from '@/components/dialog'
import { SectionPageLayout } from '@/components/layout'
import { TokenAdmissionFields } from '@/components/token-admission-fields'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Textarea } from '@/components/ui/textarea'
import {
  SecureVerificationDialog,
  useSecureVerification,
  type VerificationOperation,
} from '@/features/auth/secure-verification'
import { useOperationLifetime } from '@/features/subsites/hooks/use-operation-lifetime'
import {
  DIALOG_DRAFT_PREFIX,
  dialogDraftStorage,
} from '@/lib/dialog-draft-storage'
import { formatNumber, formatQuota } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { DEFAULT_ADMISSION_POLICY } from '@/lib/token-admission'
import { useAuthStore } from '@/stores/auth-store'

import {
  defaultTeamKeyGrant,
  teamRead,
  teamWrite,
  type Team,
  type TeamMember,
  type TeamInvitation,
  type TeamKey,
  type TeamWalletEntry,
  type TeamUsage,
  type TeamKeyGrant,
} from './api'
import { TeamSettingsForm } from './settings-form'

type TeamAction = {
  method: 'post' | 'patch' | 'put' | 'delete'
  path: string
  body?: unknown
  verification?: VerificationOperation
}

const walletAttempts = new Map<string, string>()

function readWalletAttempt(scope: string): string | undefined {
  try {
    return dialogDraftStorage()?.getItem(scope) ?? walletAttempts.get(scope)
  } catch {
    return walletAttempts.get(scope)
  }
}

function recordWalletAttempt(scope: string, refID?: string) {
  if (refID) walletAttempts.set(scope, refID)
  else walletAttempts.delete(scope)
  try {
    if (refID) dialogDraftStorage()?.setItem(scope, refID)
    else dialogDraftStorage()?.removeItem(scope)
  } catch {
    /* Disabled storage retains the request in this browser context. */
  }
}

export function Teams() {
  const user = useAuthStore((state) => state.auth.user)
  const session = useAuthStore((state) => state.auth.session?.sid)
  return (
    <TeamConsole
      key={`${user?.id}:${session}:${user?.role}:${user?.subsite_id}`}
    />
  )
}

function TeamConsole() {
  const { t } = useTranslation()
  const client = useQueryClient()
  const userID = useAuthStore((state) => state.auth.user?.id)
  const sessionID = useAuthStore((state) => state.auth.session?.sid)
  const role = useAuthStore((state) => state.auth.user?.role)
  const subsiteID = useAuthStore((state) => state.auth.user?.subsite_id)
  const scope = ['teams', userID, sessionID, role, subsiteID] as const
  const [selected, setSelected] = useState<number | null>(null)
  const teams = useQuery({
    queryKey: scope,
    queryFn: ({ signal }) => teamRead<Team[]>('', signal),
    enabled: Boolean(userID && sessionID),
  })
  const team =
    teams.data?.find((item) => item.id === selected) ?? teams.data?.[0]
  const teamID = team?.id
  const walletScope = `${DIALOG_DRAFT_PREFIX}team-wallet:${userID}:${sessionID}:${subsiteID}:${teamID}`
  const [walletRevision, setWalletRevision] = useState(0)
  const walletAttempt = readWalletAttempt(walletScope)
  const members = useQuery({
    queryKey: [...scope, teamID, 'members'],
    queryFn: ({ signal }) =>
      teamRead<TeamMember[]>(`/${teamID}/members`, signal),
    enabled: Boolean(teamID),
  })
  const actor =
    !teams.isError && !members.isError
      ? members.data?.find((member) => member.user_id === userID)
      : undefined
  const owner = actor?.role === 'owner'
  const manager = owner || actor?.role === 'admin'
  const keys = useQuery({
    queryKey: [...scope, teamID, 'keys'],
    queryFn: ({ signal }) => teamRead<TeamKey[]>(`/${teamID}/keys`, signal),
    enabled: Boolean(teamID),
  })
  const ledger = useQuery({
    queryKey: [...scope, teamID, 'ledger'],
    queryFn: ({ signal }) =>
      teamRead<TeamWalletEntry[]>(`/${teamID}/wallet/ledger`, signal),
    enabled: Boolean(teamID) && manager,
  })
  const transferStatus = useQuery({
    queryKey: [...scope, teamID, 'wallet-attempt', walletAttempt],
    queryFn: ({ signal }) =>
      teamRead<TeamWalletEntry[]>(
        `/${teamID}/wallet/ledger?ref_id=${encodeURIComponent(walletAttempt ?? '')}`,
        signal
      ),
    enabled: Boolean(teamID && walletAttempt && manager),
    retry: false,
  })
  const recoveredTransfer = transferStatus.data?.some(
    (entry) => entry.ref_id === walletAttempt && entry.actor_id === userID
  )
  const invites = useQuery({
    queryKey: [...scope, teamID, 'invitations'],
    queryFn: ({ signal }) =>
      teamRead<TeamInvitation[]>(`/${teamID}/invitations`, signal),
    enabled: Boolean(teamID) && manager,
  })
  const mine = useQuery({
    queryKey: [...scope, 'invitations', 'mine'],
    queryFn: ({ signal }) =>
      teamRead<TeamInvitation[]>('/invitations/mine', signal),
    enabled: Boolean(userID && sessionID),
  })
  const usage = useQuery({
    queryKey: [...scope, teamID, 'usage'],
    queryFn: ({ signal }) => teamRead<TeamUsage>(`/${teamID}/usage`, signal),
    enabled: Boolean(teamID),
  })
  const verification = useSecureVerification()
  const { cancel: cancelVerification } = verification
  const [createOpen, setCreateOpen] = useState(false)
  const [name, setName] = useState('')
  const [inviteToken, setInviteToken] = useState('')
  const [newSecret, setNewSecret] = useState<string | null>(null)
  const [amount, setAmount] = useState('')
  const [recipient, setRecipient] = useState('')
  const [inviteRole, setInviteRole] = useState<'member' | 'admin'>('member')
  const [keyGrant, setKeyGrant] = useState<TeamKeyGrant>(defaultTeamKeyGrant)
  const [autoGroupsText, setAutoGroupsText] = useState('')
  const [editingKey, setEditingKey] = useState<number | null>(null)
  const [targetOwner, setTargetOwner] = useState('')
  const [confirm, setConfirm] = useState<TeamAction | null>(null)
  const [pending, setPending] = useState(false)
  const active = useRef<AbortController | null>(null)
  const cancel = useCallback(() => {
    active.current?.abort()
    active.current = null
    cancelVerification()
  }, [cancelVerification])
  const lifetime = useOperationLifetime(cancel, () => {
    setPending(false)
    setNewSecret(null)
    setConfirm(null)
  })
  const run = async (action: TeamAction) => {
    if (active.current || !lifetime.mounted.current) return
    const walletRef =
      action.verification?.scope === 'team.wallet'
        ? action.verification.context.ref_id
        : undefined
    if (walletRef && readWalletAttempt(walletScope)) return
    const attempt = new AbortController()
    const isCurrent = lifetime.capture()
    active.current = attempt
    setPending(true)
    try {
      let proof: string | undefined
      if (action.verification) {
        const result = await verification.requestVerification(
          action.verification
        )
        if (!result || !isCurrent()) return
        proof = result.proof_token
      }
      if (walletRef) {
        recordWalletAttempt(walletScope, walletRef)
        setWalletRevision((value) => value + 1)
      }
      const result = await teamWrite<unknown>(
        action.method,
        action.path,
        action.body,
        proof,
        attempt.signal
      )
      if (walletRef) recordWalletAttempt(walletScope)
      if (!isCurrent()) return
      if (result && typeof result === 'object') {
        if ('token' in result && typeof result.token === 'string') {
          setNewSecret(result.token)
        }
        if ('key' in result && typeof result.key === 'string') {
          setNewSecret(`sk-${result.key}`)
        }
      }
      setCreateOpen(false)
      setConfirm(null)
      setEditingKey(null)
      setKeyGrant(defaultTeamKeyGrant)
      setAutoGroupsText('')
      await client.invalidateQueries({ queryKey: scope })
      await client.invalidateQueries({ queryKey: ['user', 'self', 'balance'] })
    } catch (error) {
      if (
        walletRef &&
        axios.isAxiosError(error) &&
        [400, 401, 403, 404, 409, 422].includes(error.response?.status ?? 0)
      ) {
        recordWalletAttempt(walletScope)
      }
      if (isCurrent()) {
        if (walletRef) setWalletRevision((value) => value + 1)
        handleServerError(error)
        await client.invalidateQueries({ queryKey: scope })
      }
    } finally {
      if (active.current === attempt) {
        active.current = null
        if (isCurrent()) setPending(false)
      }
    }
  }
  const mutation = { isPending: pending }
  const transfer = (action: 'deposit' | 'withdraw') => {
    const value = Number(amount)
    if (
      !teamID ||
      readWalletAttempt(walletScope) ||
      !Number.isSafeInteger(value) ||
      value <= 0
    ) {
      return
    }
    const refID = crypto.randomUUID()
    setConfirm({
      method: 'post',
      path: `/${teamID}/wallet/${action}`,
      body: { amount: value, ref_id: refID, note: '' },
      verification: {
        scope: 'team.wallet',
        context: {
          team_id: teamID,
          action,
          amount: value,
          ref_id: refID,
          note: '',
        },
      },
    })
  }
  const saveKey = () => {
    if (!teamID) return
    const action = editingKey ? 'update' : 'create'
    const grant: TeamKeyGrant = {
      ...keyGrant,
      auto_groups: autoGroupsText
        .split(/[\n,]+/)
        .map((group) => group.trim())
        .filter(Boolean),
    }
    run({
      method: editingKey ? 'put' : 'post',
      path: `/${teamID}/keys${editingKey ? `/${editingKey}` : ''}`,
      body: grant,
      verification: {
        scope: 'team.key',
        context: {
          team_id: teamID,
          action,
          token_id: editingKey ?? 0,
          grant,
        },
      },
    })
  }
  const numberCell = (value: number) => formatNumber(value)
  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t('Teams')}</SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <Button onClick={() => setCreateOpen(true)}>{t('Create team')}</Button>
      </SectionPageLayout.Actions>
      <SectionPageLayout.Toolbar>
        <div className='flex flex-wrap items-center gap-2'>
          <NativeSelect
            aria-label={t('Team')}
            value={teamID ?? ''}
            disabled={mutation.isPending}
            onChange={(event) => {
              setSelected(Number(event.target.value))
              setNewSecret(null)
              setEditingKey(null)
              setKeyGrant(defaultTeamKeyGrant)
              setAutoGroupsText('')
              setAmount('')
              setRecipient('')
              setInviteRole('member')
              setTargetOwner('')
              setConfirm(null)
            }}
          >
            {(teams.data ?? []).map((item) => (
              <NativeSelectOption key={item.id} value={item.id}>
                {item.name}
              </NativeSelectOption>
            ))}
          </NativeSelect>
          <Button
            variant='outline'
            disabled={teams.isFetching}
            onClick={() =>
              void client.invalidateQueries({ queryKey: ['teams'] })
            }
          >
            {t('Refresh')}
          </Button>
        </div>
      </SectionPageLayout.Toolbar>
      <SectionPageLayout.Content>
        <div className='space-y-6'>
          {(teams.isLoading || members.isLoading) && (
            <p role='status'>{t('Loading...')}</p>
          )}
          {teams.isError && <p role='alert'>{t('Failed to load teams')}</p>}
          {!teams.isLoading && teams.data?.length === 0 && (
            <p className='text-muted-foreground'>
              {t('Create a team to share a wallet and API keys')}
            </p>
          )}
          <section
            className='flex flex-wrap items-end gap-2'
            aria-label={t('Join team')}
          >
            <div className='min-w-0 flex-1'>
              <Label htmlFor='team-invite-token'>{t('Invitation token')}</Label>
              <Input
                id='team-invite-token'
                value={inviteToken}
                onChange={(event) => setInviteToken(event.target.value)}
                autoComplete='off'
              />
            </div>
            <Button
              variant='outline'
              disabled={mutation.isPending || inviteToken.length !== 64}
              onClick={() =>
                run({
                  method: 'post',
                  path: '/invitations/accept',
                  body: { token: inviteToken },
                })
              }
            >
              {t('Join team')}
            </Button>
          </section>
          {(mine.data ?? []).length > 0 && (
            <StaticDataTable
              data={mine.data ?? []}
              getRowKey={(row) => row.id}
              columns={[
                {
                  id: 'team',
                  header: t('Team'),
                  cell: (row) => numberCell(row.team_id),
                },
                { id: 'role', header: t('Role'), cell: (row) => t(row.role) },
                {
                  id: 'action',
                  header: t('Actions'),
                  cell: (row) => (
                    <div className='flex gap-2'>
                      <Button
                        variant='outline'
                        disabled={mutation.isPending}
                        onClick={() =>
                          run({
                            method: 'post',
                            path: `/invitations/${row.id}/accept`,
                          })
                        }
                      >
                        {t('Accept')}
                      </Button>
                      <Button
                        variant='ghost'
                        disabled={mutation.isPending}
                        onClick={() =>
                          run({
                            method: 'post',
                            path: `/invitations/${row.id}/decline`,
                          })
                        }
                      >
                        {t('Decline')}
                      </Button>
                    </div>
                  ),
                },
              ]}
            />
          )}
          {team && (
            <>
              <dl className='grid grid-cols-1 gap-4 border-y py-4 sm:grid-cols-3'>
                {[
                  [t('Team balance'), team.quota],
                  [t('Reserved quota'), team.reserved_quota],
                  [t('Used quota'), team.used_quota],
                ].map(([label, value]) => (
                  <div key={String(label)}>
                    <dt className='text-muted-foreground text-sm'>{label}</dt>
                    <dd className='mt-1 text-xl font-semibold tabular-nums'>
                      {formatQuota(Number(value))}
                    </dd>
                  </div>
                ))}
              </dl>
              <Tabs key={team.id} defaultValue='members'>
                <TabsList className='h-auto max-w-full flex-wrap'>
                  {[
                    'members',
                    'keys',
                    'usage',
                    ...(manager ? ['wallet', 'invitations'] : []),
                    ...(owner ? ['settings'] : []),
                  ].map((value) => (
                    <TabsTrigger key={value} value={value}>
                      {t(
                        {
                          members: 'Members',
                          keys: 'API keys',
                          usage: 'Usage',
                          wallet: 'Team wallet',
                          invitations: 'Invitations',
                          settings: 'Settings',
                        }[value] ?? value
                      )}
                    </TabsTrigger>
                  ))}
                </TabsList>
                <TabsContent value='members' className='space-y-4'>
                  <StaticDataTable
                    data={members.data ?? []}
                    getRowKey={(row) => row.id}
                    columns={[
                      {
                        id: 'user',
                        header: t('User ID'),
                        cell: (row) => numberCell(row.user_id),
                      },
                      {
                        id: 'role',
                        header: t('Role'),
                        cell: (row) =>
                          owner && row.role !== 'owner' ? (
                            <NativeSelect
                              aria-label={t('Role')}
                              value={row.role}
                              disabled={mutation.isPending}
                              onChange={(event) =>
                                run({
                                  method: 'patch',
                                  path: `/${teamID}/members/${row.user_id}`,
                                  body: { role: event.target.value },
                                })
                              }
                            >
                              <NativeSelectOption value='member'>
                                {t('Member')}
                              </NativeSelectOption>
                              <NativeSelectOption value='admin'>
                                {t('Admin')}
                              </NativeSelectOption>
                            </NativeSelect>
                          ) : (
                            <span className='inline-flex items-center gap-1.5'>
                              {row.role === 'owner' && (
                                <Crown className='size-4' aria-hidden='true' />
                              )}
                              {row.role === 'admin' && (
                                <ShieldCheck
                                  className='size-4'
                                  aria-hidden='true'
                                />
                              )}
                              {row.role === 'member' && (
                                <UserRound
                                  className='size-4'
                                  aria-hidden='true'
                                />
                              )}
                              {t(row.role)}
                            </span>
                          ),
                      },
                      {
                        id: 'used',
                        header: t('Used quota'),
                        cell: (row) => formatQuota(row.used_quota),
                      },
                      {
                        id: 'limit',
                        header: t('Quota limit'),
                        cell: (row) =>
                          (owner && row.role !== 'owner') ||
                          (manager && row.role === 'member') ? (
                            <Input
                              type='number'
                              min='0'
                              aria-label={t('Quota limit')}
                              defaultValue={row.quota_limit}
                              onBlur={(event) => {
                                const value = Number(event.target.value)
                                if (
                                  Number.isSafeInteger(value) &&
                                  value >= 0 &&
                                  value !== row.quota_limit
                                ) {
                                  run({
                                    method: 'patch',
                                    path: `/${teamID}/members/${row.user_id}`,
                                    body: { quota_limit: value },
                                  })
                                }
                              }}
                            />
                          ) : (
                            formatQuota(row.quota_limit)
                          ),
                      },
                      {
                        id: 'status',
                        header: t('Status'),
                        cell: (row) => (
                          <span className='inline-flex items-center gap-1.5'>
                            {row.status === 'active' ? (
                              <CircleCheck
                                className='size-4'
                                aria-hidden='true'
                              />
                            ) : (
                              <Pause className='size-4' aria-hidden='true' />
                            )}
                            {t(row.status)}
                          </span>
                        ),
                      },
                      {
                        id: 'actions',
                        header: t('Actions'),
                        cell: (row) =>
                          (owner && row.role !== 'owner') ||
                          (manager && row.role === 'member') ? (
                            <div className='flex flex-wrap gap-2'>
                              <Button
                                variant='outline'
                                disabled={mutation.isPending}
                                onClick={() =>
                                  run({
                                    method: 'patch',
                                    path: `/${teamID}/members/${row.user_id}`,
                                    body: {
                                      status:
                                        row.status === 'active'
                                          ? 'suspended'
                                          : 'active',
                                    },
                                  })
                                }
                              >
                                {t(
                                  row.status === 'active' ? 'Suspend' : 'Enable'
                                )}
                              </Button>
                              <Button
                                variant='ghost'
                                disabled={mutation.isPending}
                                onClick={() =>
                                  setConfirm({
                                    method: 'delete',
                                    path: `/${teamID}/members/${row.user_id}`,
                                  })
                                }
                              >
                                {t('Remove')}
                              </Button>
                              {owner && (
                                <Button
                                  variant='ghost'
                                  disabled={mutation.isPending}
                                  onClick={() =>
                                    setConfirm({
                                      method: 'post',
                                      path: `/${teamID}/members/${row.user_id}/reset-quota`,
                                    })
                                  }
                                >
                                  {t('Reset quota')}
                                </Button>
                              )}
                            </div>
                          ) : null,
                      },
                    ]}
                  />
                  {!owner && (
                    <Button
                      variant='outline'
                      onClick={() =>
                        setConfirm({ method: 'post', path: `/${teamID}/leave` })
                      }
                    >
                      {t('Leave team')}
                    </Button>
                  )}
                </TabsContent>
                <TabsContent
                  value='wallet'
                  className='space-y-4'
                  data-attempt-revision={walletRevision}
                >
                  {walletAttempt && (
                    <div className='space-y-2'>
                      <p role='status'>
                        {t(
                          recoveredTransfer
                            ? 'The original team transfer was found.'
                            : 'The transfer result is unknown. Refresh its status before another submission.'
                        )}
                      </p>
                      <Button
                        variant='outline'
                        disabled={transferStatus.isFetching}
                        onClick={() => {
                          if (recoveredTransfer) {
                            recordWalletAttempt(walletScope)
                            setWalletRevision((value) => value + 1)
                            setConfirm(null)
                          } else {
                            void transferStatus.refetch()
                          }
                        }}
                      >
                        {t(recoveredTransfer ? 'Close' : 'Refresh')}
                      </Button>
                    </div>
                  )}
                  <div className='flex flex-wrap items-end gap-2'>
                    <div>
                      <Label htmlFor='team-transfer-amount'>
                        {t('Amount in quota units')}
                      </Label>
                      <Input
                        id='team-transfer-amount'
                        type='number'
                        min='1'
                        step='1'
                        value={amount}
                        onChange={(event) => setAmount(event.target.value)}
                      />
                    </div>
                    <Button
                      variant='outline'
                      disabled={
                        mutation.isPending ||
                        Boolean(walletAttempt) ||
                        ledger.isError
                      }
                      onClick={() => transfer('deposit')}
                    >
                      {t('Deposit')}
                    </Button>
                    {owner && (
                      <Button
                        variant='outline'
                        disabled={
                          mutation.isPending ||
                          Boolean(walletAttempt) ||
                          ledger.isError
                        }
                        onClick={() => transfer('withdraw')}
                      >
                        {t('Withdraw')}
                      </Button>
                    )}
                  </div>
                  <StaticDataTable
                    data={ledger.data ?? []}
                    getRowKey={(row) => row.id}
                    columns={[
                      {
                        id: 'action',
                        header: t('Action'),
                        cell: (row) => t(row.action),
                      },
                      {
                        id: 'amount',
                        header: t('Amount'),
                        cell: (row) => formatQuota(row.amount),
                      },
                      {
                        id: 'balance',
                        header: t('Team balance'),
                        cell: (row) => formatQuota(row.team_quota_after),
                      },
                      {
                        id: 'ref',
                        header: t('Reference'),
                        cell: (row) => row.ref_id,
                      },
                    ]}
                  />
                </TabsContent>
                <TabsContent value='invitations' className='space-y-4'>
                  <div className='flex flex-wrap items-end gap-2'>
                    <div>
                      <Label htmlFor='team-invite-user'>
                        {t('User ID, or 0 for invitation link')}
                      </Label>
                      <Input
                        id='team-invite-user'
                        type='number'
                        min='0'
                        value={recipient}
                        onChange={(event) => setRecipient(event.target.value)}
                      />
                    </div>
                    <NativeSelect
                      aria-label={t('Invitation role')}
                      value={inviteRole}
                      onChange={(event) =>
                        setInviteRole(
                          event.target.value === 'admin' ? 'admin' : 'member'
                        )
                      }
                    >
                      <NativeSelectOption value='member'>
                        {t('Member')}
                      </NativeSelectOption>
                      {owner && (
                        <NativeSelectOption value='admin'>
                          {t('Admin')}
                        </NativeSelectOption>
                      )}
                    </NativeSelect>
                    <Button
                      variant='outline'
                      disabled={mutation.isPending}
                      onClick={() =>
                        run({
                          method: 'post',
                          path: `/${teamID}/invitations`,
                          body: {
                            invitee_id: Number(recipient),
                            role: inviteRole,
                            max_uses: 1,
                            ttl_hours: 168,
                          },
                        })
                      }
                    >
                      {t('Create invitation')}
                    </Button>
                  </div>
                  <StaticDataTable
                    data={invites.data ?? []}
                    getRowKey={(row) => row.id}
                    columns={[
                      {
                        id: 'target',
                        header: t('User ID'),
                        cell: (row) => numberCell(row.invitee_id),
                      },
                      {
                        id: 'status',
                        header: t('Status'),
                        cell: (row) => t(row.status),
                      },
                      {
                        id: 'action',
                        header: t('Actions'),
                        cell: (row) =>
                          row.status === 'pending' ? (
                            <Button
                              variant='ghost'
                              disabled={mutation.isPending}
                              onClick={() =>
                                run({
                                  method: 'delete',
                                  path: `/${teamID}/invitations/${row.id}`,
                                })
                              }
                            >
                              {t('Revoke')}
                            </Button>
                          ) : null,
                      },
                    ]}
                  />
                </TabsContent>
                <TabsContent value='keys' className='space-y-4'>
                  <StaticDataTable
                    data={keys.data ?? []}
                    getRowKey={(row) => row.id}
                    columns={[
                      {
                        id: 'name',
                        header: t('Name'),
                        cell: (row) => row.name,
                      },
                      {
                        id: 'key',
                        header: t('API key'),
                        cell: (row) => row.key,
                      },
                      {
                        id: 'quota',
                        header: t('Quota'),
                        cell: (row) =>
                          row.unlimited_quota
                            ? t('Unlimited')
                            : formatQuota(row.remain_quota),
                      },
                      {
                        id: 'actions',
                        header: t('Actions'),
                        cell: (row) => (
                          <div className='flex gap-2'>
                            <Button
                              variant='outline'
                              disabled={mutation.isPending}
                              onClick={() => {
                                setEditingKey(row.id)
                                setAutoGroupsText(
                                  (row.auto_groups ?? []).join('\n')
                                )
                                setKeyGrant({
                                  ...defaultTeamKeyGrant,
                                  name: row.name,
                                  status: row.status,
                                  expired_time: row.expired_time,
                                  remain_quota: row.remain_quota,
                                  unlimited_quota: row.unlimited_quota,
                                  group: row.group,
                                  auto_groups: row.auto_groups ?? [],
                                  cross_group_retry: row.cross_group_retry,
                                  model_limits_enabled:
                                    row.model_limits_enabled,
                                  model_limits: row.model_limits,
                                  allow_ips: row.allow_ips ?? '',
                                  admission:
                                    row.admission ?? DEFAULT_ADMISSION_POLICY,
                                })
                              }}
                            >
                              {t('Edit')}
                            </Button>
                            <Button
                              variant='ghost'
                              disabled={mutation.isPending}
                              onClick={() =>
                                setConfirm({
                                  method: 'delete',
                                  path: `/${teamID}/keys/${row.id}`,
                                })
                              }
                            >
                              {t('Revoke')}
                            </Button>
                          </div>
                        ),
                      },
                    ]}
                  />
                  {(manager || team.allow_member_keys) && (
                    <section
                      className='space-y-3'
                      aria-label={t('Team API key')}
                    >
                      <div className='grid gap-3 sm:grid-cols-2'>
                        <div>
                          <Label htmlFor='team-key-name'>{t('Name')}</Label>
                          <Input
                            id='team-key-name'
                            value={keyGrant.name}
                            onChange={(event) =>
                              setKeyGrant({
                                ...keyGrant,
                                name: event.target.value,
                              })
                            }
                          />
                        </div>
                        <div>
                          <Label htmlFor='team-key-quota'>
                            {t('Quota limit')}
                          </Label>
                          <Input
                            id='team-key-quota'
                            type='number'
                            min='0'
                            step='1'
                            value={keyGrant.remain_quota}
                            onChange={(event) =>
                              setKeyGrant({
                                ...keyGrant,
                                remain_quota: Number(event.target.value),
                              })
                            }
                          />
                        </div>
                        <div>
                          <Label htmlFor='team-key-expiry'>
                            {t('Expiry timestamp, -1 for never')}
                          </Label>
                          <Input
                            id='team-key-expiry'
                            type='number'
                            value={keyGrant.expired_time}
                            onChange={(event) =>
                              setKeyGrant({
                                ...keyGrant,
                                expired_time: Number(event.target.value),
                              })
                            }
                          />
                        </div>
                        <div>
                          <Label htmlFor='team-key-group'>{t('Group')}</Label>
                          <Input
                            id='team-key-group'
                            value={keyGrant.group}
                            onChange={(event) => {
                              const group = event.target.value
                              if (group !== 'auto') setAutoGroupsText('')
                              setKeyGrant({
                                ...keyGrant,
                                group,
                                cross_group_retry:
                                  group === 'auto' &&
                                  keyGrant.cross_group_retry,
                              })
                            }}
                          />
                        </div>
                      </div>
                      <NativeSelect
                        aria-label={t('Quota mode')}
                        value={
                          keyGrant.unlimited_quota ? 'unlimited' : 'limited'
                        }
                        onChange={(event) =>
                          setKeyGrant({
                            ...keyGrant,
                            unlimited_quota: event.target.value === 'unlimited',
                          })
                        }
                      >
                        <NativeSelectOption value='limited'>
                          {t('Limited')}
                        </NativeSelectOption>
                        <NativeSelectOption value='unlimited'>
                          {t('Unlimited')}
                        </NativeSelectOption>
                      </NativeSelect>
                      <NativeSelect
                        aria-label={t('API key status')}
                        value={keyGrant.status}
                        onChange={(event) =>
                          setKeyGrant({
                            ...keyGrant,
                            status: Number(event.target.value),
                          })
                        }
                      >
                        <NativeSelectOption value='1'>
                          {t('Enabled')}
                        </NativeSelectOption>
                        <NativeSelectOption value='2'>
                          {t('Disabled')}
                        </NativeSelectOption>
                      </NativeSelect>
                      {keyGrant.group === 'auto' && (
                        <>
                          <div>
                            <Label htmlFor='team-key-auto-groups'>
                              {t('Auto groups, one per line')}
                            </Label>
                            <Textarea
                              id='team-key-auto-groups'
                              value={autoGroupsText}
                              onChange={(event) =>
                                setAutoGroupsText(event.target.value)
                              }
                            />
                          </div>
                          <NativeSelect
                            aria-label={t('Cross-group retry')}
                            value={
                              keyGrant.cross_group_retry
                                ? 'enabled'
                                : 'disabled'
                            }
                            onChange={(event) =>
                              setKeyGrant({
                                ...keyGrant,
                                cross_group_retry:
                                  event.target.value === 'enabled',
                              })
                            }
                          >
                            <NativeSelectOption value='disabled'>
                              {t('Disabled')}
                            </NativeSelectOption>
                            <NativeSelectOption value='enabled'>
                              {t('Enabled')}
                            </NativeSelectOption>
                          </NativeSelect>
                        </>
                      )}
                      <NativeSelect
                        aria-label={t('Model restrictions')}
                        value={
                          keyGrant.model_limits_enabled ? 'enabled' : 'disabled'
                        }
                        onChange={(event) =>
                          setKeyGrant({
                            ...keyGrant,
                            model_limits_enabled:
                              event.target.value === 'enabled',
                          })
                        }
                      >
                        <NativeSelectOption value='disabled'>
                          {t('Disabled')}
                        </NativeSelectOption>
                        <NativeSelectOption value='enabled'>
                          {t('Enabled')}
                        </NativeSelectOption>
                      </NativeSelect>
                      {keyGrant.model_limits_enabled && (
                        <div>
                          <Label htmlFor='team-key-models'>
                            {t('Allowed models, separated by commas')}
                          </Label>
                          <Textarea
                            id='team-key-models'
                            value={keyGrant.model_limits}
                            onChange={(event) =>
                              setKeyGrant({
                                ...keyGrant,
                                model_limits: event.target.value,
                              })
                            }
                          />
                        </div>
                      )}
                      <div>
                        <Label htmlFor='team-key-ips'>
                          {t('Allowed IP addresses')}
                        </Label>
                        <Textarea
                          id='team-key-ips'
                          value={keyGrant.allow_ips ?? ''}
                          onChange={(event) =>
                            setKeyGrant({
                              ...keyGrant,
                              allow_ips: event.target.value,
                            })
                          }
                        />
                      </div>
                      <TokenAdmissionFields
                        value={keyGrant.admission ?? DEFAULT_ADMISSION_POLICY}
                        disabled={mutation.isPending}
                        onChange={(admission) =>
                          setKeyGrant({ ...keyGrant, admission })
                        }
                      />
                      <div className='flex gap-2'>
                        <Button
                          variant='outline'
                          disabled={mutation.isPending || !keyGrant.name.trim()}
                          onClick={saveKey}
                        >
                          {t(editingKey ? 'Save changes' : 'Create API key')}
                        </Button>
                        {editingKey && (
                          <Button
                            variant='ghost'
                            onClick={() => {
                              setEditingKey(null)
                              setKeyGrant(defaultTeamKeyGrant)
                              setAutoGroupsText('')
                            }}
                          >
                            {t('Cancel')}
                          </Button>
                        )}
                      </div>
                    </section>
                  )}
                </TabsContent>
                <TabsContent value='usage' className='space-y-4'>
                  <p>
                    {t('Requests')}:{' '}
                    {numberCell(usage.data?.summary.requests ?? 0)} ·{' '}
                    {t('Used quota')}:{' '}
                    {formatQuota(usage.data?.summary.quota ?? 0)}
                  </p>
                  <StaticDataTable
                    data={usage.data?.items ?? []}
                    getRowKey={(row) => row.id}
                    columns={[
                      {
                        id: 'user',
                        header: t('User ID'),
                        cell: (row) => numberCell(row.user_id),
                      },
                      {
                        id: 'request',
                        header: t('Reference'),
                        cell: (row) => row.request_id,
                      },
                      {
                        id: 'quota',
                        header: t('Used quota'),
                        cell: (row) => formatQuota(row.actual),
                      },
                      {
                        id: 'input',
                        header: t('Input tokens'),
                        cell: (row) => numberCell(row.input_tokens),
                      },
                      {
                        id: 'output',
                        header: t('Output tokens'),
                        cell: (row) => numberCell(row.output_tokens),
                      },
                    ]}
                  />
                </TabsContent>
                <TabsContent value='settings' className='space-y-4'>
                  <TeamSettingsForm
                    key={team.id}
                    team={team}
                    pending={mutation.isPending}
                    onSubmit={(values) =>
                      run({
                        method: 'patch',
                        path: `/${teamID}`,
                        body: values,
                      })
                    }
                  />
                  <div className='flex flex-wrap items-end gap-2'>
                    <div>
                      <Label htmlFor='team-new-owner'>
                        {t('New owner user ID')}
                      </Label>
                      <Input
                        id='team-new-owner'
                        type='number'
                        min='1'
                        value={targetOwner}
                        onChange={(event) => setTargetOwner(event.target.value)}
                      />
                    </div>
                    <Button
                      variant='outline'
                      disabled={mutation.isPending || !targetOwner}
                      onClick={() =>
                        setConfirm({
                          method: 'post',
                          path: `/${teamID}/transfer-ownership`,
                          body: { target_id: Number(targetOwner) },
                          verification: {
                            scope: 'team.ownership',
                            context: {
                              team_id: team.id,
                              action: 'transfer',
                              target_id: Number(targetOwner),
                            },
                          },
                        })
                      }
                    >
                      {t('Transfer ownership')}
                    </Button>
                  </div>
                  <Button
                    variant='outline'
                    disabled={
                      mutation.isPending ||
                      team.reserved_quota !== 0 ||
                      team.quota !== 0
                    }
                    onClick={() =>
                      setConfirm({
                        method: 'delete',
                        path: `/${teamID}`,
                        verification: {
                          scope: 'team.ownership',
                          context: {
                            team_id: team.id,
                            action: 'dissolve',
                            target_id: 0,
                          },
                        },
                      })
                    }
                  >
                    {t('Dissolve team')}
                  </Button>
                </TabsContent>
              </Tabs>
            </>
          )}
        </div>
        <Dialog
          open={createOpen}
          onOpenChange={setCreateOpen}
          title={t('Create team')}
          contentHeight='auto'
          footer={
            <Button
              disabled={mutation.isPending || !name.trim()}
              onClick={() =>
                run({
                  method: 'post',
                  path: '',
                  body: { name: name.trim(), allow_member_keys: true },
                })
              }
            >
              {t('Create team')}
            </Button>
          }
        >
          <Label htmlFor='team-name'>{t('Name')}</Label>
          <Input
            id='team-name'
            value={name}
            onChange={(event) => setName(event.target.value)}
            maxLength={100}
          />
        </Dialog>
        <Dialog
          open={newSecret !== null}
          onOpenChange={(open) => {
            if (!open) setNewSecret(null)
          }}
          title={t('Copy before closing')}
          description={t('This secret is shown only once')}
          contentHeight='auto'
        >
          <div className='flex min-w-0 items-center gap-2'>
            <code className='min-w-0 flex-1 break-all'>{newSecret}</code>
            <CopyButton value={newSecret ?? ''} />
          </div>
        </Dialog>
        <ConfirmDialog
          open={confirm !== null && !verification.isActive}
          onOpenChange={(open) => {
            if (!open && !mutation.isPending) setConfirm(null)
          }}
          title={t('Confirm team operation')}
          desc={t('Review this team operation before continuing')}
          isLoading={mutation.isPending}
          handleConfirm={() => {
            if (confirm) run(confirm)
          }}
        />
        <SecureVerificationDialog {...verification.dialogProps} />
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
