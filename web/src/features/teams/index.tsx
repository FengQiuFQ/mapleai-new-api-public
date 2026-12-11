import { useQuery, useQueryClient } from '@tanstack/react-query'
import axios from 'axios'
import {
  ArrowLeft,
  CircleCheck,
  Crown,
  Pause,
  Plus,
  RefreshCw,
  ShieldCheck,
  UserPlus,
  UserRound,
} from 'lucide-react'
import { useCallback, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { CopyButton } from '@/components/copy-button'
import { StaticDataTable } from '@/components/data-table'
import { Dialog } from '@/components/dialog'
import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { LoadingState } from '@/components/loading-state'
import { TokenAdmissionFields } from '@/components/token-admission-fields'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Field, FieldGroup, FieldLabel } from '@/components/ui/field'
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
import { ApiKeyExpiryField } from '@/features/keys/components/api-key-expiry-field'
import { useOperationLifetime } from '@/features/subsites/hooks/use-operation-lifetime'
import {
  DIALOG_DRAFT_PREFIX,
  dialogDraftStorage,
} from '@/lib/dialog-draft-storage'
import {
  formatNumber,
  formatQuota,
  formatTimestamp,
  getEditableQuotaStep,
  parseQuotaFromDollars,
  quotaUnitsToEditableAmount,
} from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { DEFAULT_ADMISSION_POLICY } from '@/lib/token-admission'
import { useAuthStore } from '@/stores/auth-store'

import {
  defaultTeamKeyGrant,
  TEAM_ROLE_LABELS,
  TEAM_STATUS_LABELS,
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
import { TeamKeyGroupField } from './key-group-field'
import { TeamOverview } from './overview'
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
  const team = teams.data?.find((item) => item.id === selected)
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
  const [joinOpen, setJoinOpen] = useState(false)
  const [keyOpen, setKeyOpen] = useState(false)
  const [secretKind, setSecretKind] = useState<'key' | 'invitation'>('key')
  const [inviteToken, setInviteToken] = useState('')
  const [newSecret, setNewSecret] = useState<string | null>(null)
  const [amount, setAmount] = useState('')
  const [recipient, setRecipient] = useState('')
  const [invitationType, setInvitationType] = useState<'token' | 'direct'>(
    'token'
  )
  const [invitationUses, setInvitationUses] = useState('1')
  const [invitationHours, setInvitationHours] = useState('168')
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
          setSecretKind('invitation')
          setNewSecret(result.token)
        }
        if ('key' in result && typeof result.key === 'string') {
          setSecretKind('key')
          setNewSecret(`sk-${result.key}`)
        }
      }
      setCreateOpen(false)
      setJoinOpen(false)
      setInviteToken('')
      setKeyOpen(false)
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
    const value = parseQuotaFromDollars(Number(amount))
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
        {!team && (
          <Button onClick={() => setCreateOpen(true)}>
            <Plus className='size-4' aria-hidden='true' />
            {t('Create team')}
          </Button>
        )}
      </SectionPageLayout.Actions>
      <SectionPageLayout.Toolbar>
        <div className='flex min-w-0 flex-wrap items-center gap-2'>
          {team ? (
            <Button
              variant='ghost'
              disabled={mutation.isPending}
              onClick={() => {
                setSelected(null)
                setNewSecret(null)
                setKeyOpen(false)
                setEditingKey(null)
                setKeyGrant(defaultTeamKeyGrant)
                setAutoGroupsText('')
                setAmount('')
                setRecipient('')
                setInviteRole('member')
                setInvitationType('token')
                setInvitationUses('1')
                setInvitationHours('168')
                setTargetOwner('')
                setConfirm(null)
              }}
            >
              <ArrowLeft className='size-4' aria-hidden='true' />
              {t('All teams')}
            </Button>
          ) : (
            <p className='text-muted-foreground min-w-0 flex-1 text-sm'>
              {t(
                'Manage shared balances, members, and API keys in one workspace.'
              )}
            </p>
          )}
          {!team && (
            <Button variant='outline' onClick={() => setJoinOpen(true)}>
              <UserPlus className='size-4' aria-hidden='true' />
              {t('Join team')}
            </Button>
          )}
          <Button
            variant='outline'
            disabled={teams.isFetching}
            onClick={() => void client.invalidateQueries({ queryKey: scope })}
          >
            <RefreshCw className='size-4' aria-hidden='true' />
            {t('Refresh')}
          </Button>
        </div>
      </SectionPageLayout.Toolbar>
      <SectionPageLayout.Content>
        <div className='space-y-6'>
          {!team && (
            <TeamOverview
              teams={teams.data ?? []}
              invitations={mine.data ?? []}
              userID={userID}
              loading={teams.isLoading}
              failed={teams.isError}
              invitationsFailed={mine.isError}
              pending={mutation.isPending}
              onOpen={setSelected}
              onRetry={() => void teams.refetch()}
              onRetryInvitations={() => void mine.refetch()}
              onInvitation={(id, action) =>
                void run({
                  method: 'post',
                  path: `/invitations/${id}/${action}`,
                })
              }
            />
          )}
          {team && (
            <>
              <div className='min-w-0 space-y-2'>
                <div className='flex flex-wrap items-center gap-2'>
                  <h2 className='text-lg font-semibold wrap-anywhere'>
                    {team.name}
                  </h2>
                  <Badge variant='outline'>
                    {t(TEAM_STATUS_LABELS[team.status] || 'Disabled')}
                  </Badge>
                  {actor && (
                    <Badge variant='outline'>
                      {t(TEAM_ROLE_LABELS[actor.role])}
                    </Badge>
                  )}
                </div>
                {team.description && (
                  <p className='text-muted-foreground text-sm wrap-anywhere'>
                    {team.description}
                  </p>
                )}
              </div>
              {members.isLoading && <LoadingState />}
              {members.isError && (
                <ErrorState
                  title={t('Failed to load members')}
                  onRetry={() => void members.refetch()}
                />
              )}
              {[keys, ledger, invites, usage].some(
                (query) => query.isError
              ) && (
                <div role='alert' className='space-y-2 rounded-lg border p-4'>
                  <p>
                    {t(
                      'Some team details could not be loaded. Refresh to try again.'
                    )}
                  </p>
                  <Button
                    variant='outline'
                    onClick={() =>
                      void client.invalidateQueries({ queryKey: scope })
                    }
                  >
                    {t('Retry')}
                  </Button>
                </div>
              )}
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
                        header: t('Member'),
                        cell: (row) => (
                          <div>
                            <span className='font-medium'>
                              {row.display_name ||
                                row.username ||
                                t('User #{{id}}', { id: row.user_id })}
                            </span>
                            <p className='text-muted-foreground text-xs'>
                              {t('User ID')}: {numberCell(row.user_id)}
                            </p>
                          </div>
                        ),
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
                              {t(TEAM_ROLE_LABELS[row.role])}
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
                        cell: (row) => {
                          const editable =
                            (owner && row.role !== 'owner') ||
                            (manager && row.role === 'member')
                          if (!editable) {
                            return row.quota_limit
                              ? formatQuota(row.quota_limit)
                              : t('Unlimited')
                          }
                          return (
                            <Input
                              type='number'
                              min='0'
                              aria-label={t('Quota limit')}
                              defaultValue={quotaUnitsToEditableAmount(
                                row.quota_limit
                              )}
                              step={getEditableQuotaStep()}
                              onBlur={(event) => {
                                const value = parseQuotaFromDollars(
                                  Number(event.target.value)
                                )
                                if (
                                  Number.isSafeInteger(value) &&
                                  value >= 0 &&
                                  value !== row.quota_limit
                                ) {
                                  void run({
                                    method: 'patch',
                                    path: `/${teamID}/members/${row.user_id}`,
                                    body: { quota_limit: value },
                                  })
                                }
                              }}
                            />
                          )
                        },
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
                            {t(TEAM_STATUS_LABELS[row.status] || 'Disabled')}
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
                        {t('Amount')}
                      </Label>
                      <Input
                        id='team-transfer-amount'
                        type='number'
                        min={getEditableQuotaStep()}
                        step={getEditableQuotaStep()}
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
                        cell: (row) =>
                          t(row.action === 'deposit' ? 'Deposit' : 'Withdraw'),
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
                  <section
                    className='space-y-4 rounded-xl border p-4'
                    aria-label={t('Create invitation')}
                  >
                    <FieldGroup className='grid gap-4 sm:grid-cols-2'>
                      <Field>
                        <FieldLabel htmlFor='team-invitation-type'>
                          {t('Invitation type')}
                        </FieldLabel>
                        <NativeSelect
                          id='team-invitation-type'
                          value={invitationType}
                          onChange={(event) =>
                            setInvitationType(
                              event.target.value === 'direct'
                                ? 'direct'
                                : 'token'
                            )
                          }
                        >
                          <NativeSelectOption value='token'>
                            {t('Invitation token')}
                          </NativeSelectOption>
                          <NativeSelectOption value='direct'>
                            {t('Invite a user')}
                          </NativeSelectOption>
                        </NativeSelect>
                      </Field>
                      <Field>
                        <FieldLabel htmlFor='team-invitation-role'>
                          {t('Invitation role')}
                        </FieldLabel>
                        <NativeSelect
                          id='team-invitation-role'
                          value={inviteRole}
                          onChange={(event) =>
                            setInviteRole(
                              event.target.value === 'admin'
                                ? 'admin'
                                : 'member'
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
                      </Field>
                      {invitationType === 'direct' ? (
                        <Field>
                          <FieldLabel htmlFor='team-invite-user'>
                            {t('User ID')}
                          </FieldLabel>
                          <Input
                            id='team-invite-user'
                            type='number'
                            min='1'
                            step='1'
                            value={recipient}
                            onChange={(event) =>
                              setRecipient(event.target.value)
                            }
                          />
                        </Field>
                      ) : (
                        <Field>
                          <FieldLabel htmlFor='team-invite-uses'>
                            {t('Maximum uses')}
                          </FieldLabel>
                          <Input
                            id='team-invite-uses'
                            type='number'
                            min='1'
                            max='1000'
                            step='1'
                            value={invitationUses}
                            onChange={(event) =>
                              setInvitationUses(event.target.value)
                            }
                          />
                        </Field>
                      )}
                      <Field>
                        <FieldLabel htmlFor='team-invite-hours'>
                          {t('Valid for (hours)')}
                        </FieldLabel>
                        <Input
                          id='team-invite-hours'
                          type='number'
                          min='1'
                          max='720'
                          step='1'
                          value={invitationHours}
                          onChange={(event) =>
                            setInvitationHours(event.target.value)
                          }
                        />
                      </Field>
                    </FieldGroup>
                    <Button
                      variant='outline'
                      disabled={
                        mutation.isPending ||
                        !Number.isInteger(Number(invitationHours)) ||
                        Number(invitationHours) < 1 ||
                        Number(invitationHours) > 720 ||
                        (invitationType === 'direct'
                          ? !Number.isSafeInteger(Number(recipient)) ||
                            Number(recipient) < 1
                          : !Number.isInteger(Number(invitationUses)) ||
                            Number(invitationUses) < 1 ||
                            Number(invitationUses) > 1000)
                      }
                      onClick={() =>
                        void run({
                          method: 'post',
                          path: `/${teamID}/invitations`,
                          body: {
                            invitee_id:
                              invitationType === 'direct'
                                ? Number(recipient)
                                : 0,
                            role: inviteRole,
                            max_uses:
                              invitationType === 'direct'
                                ? 1
                                : Number(invitationUses),
                            ttl_hours: Number(invitationHours),
                          },
                        })
                      }
                    >
                      {t('Create invitation')}
                    </Button>
                  </section>
                  <StaticDataTable
                    data={invites.data ?? []}
                    getRowKey={(row) => row.id}
                    columns={[
                      {
                        id: 'target',
                        header: t('Recipient'),
                        cell: (row) =>
                          row.invitee_id
                            ? t('User #{{id}}', { id: row.invitee_id })
                            : t('Anyone with the invitation'),
                      },
                      {
                        id: 'status',
                        header: t('Status'),
                        cell: (row) => (
                          <Badge variant='outline'>
                            {t(TEAM_STATUS_LABELS[row.status] || 'Expired')}
                          </Badge>
                        ),
                      },
                      {
                        id: 'role',
                        header: t('Role'),
                        cell: (row) =>
                          t(
                            TEAM_ROLE_LABELS[
                              row.role as keyof typeof TEAM_ROLE_LABELS
                            ] || 'Member'
                          ),
                      },
                      {
                        id: 'expires',
                        header: t('Expires'),
                        cell: (row) => formatTimestamp(row.expires_time),
                      },
                      {
                        id: 'uses',
                        header: t('Uses'),
                        cell: (row) =>
                          `${numberCell(row.used_count)} / ${numberCell(row.max_uses)}`,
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
                  {(manager || team.allow_member_keys) && (
                    <div className='flex justify-end'>
                      <Button
                        variant='outline'
                        disabled={mutation.isPending}
                        onClick={() => {
                          setEditingKey(null)
                          setKeyGrant(defaultTeamKeyGrant)
                          setAutoGroupsText('')
                          setKeyOpen(true)
                        }}
                      >
                        <Plus className='size-4' aria-hidden='true' />
                        {t('Create API key')}
                      </Button>
                    </div>
                  )}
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
                                setKeyOpen(true)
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
                    <Dialog
                      open={keyOpen}
                      onOpenChange={(open) => {
                        if (!mutation.isPending) setKeyOpen(open)
                      }}
                      title={t(editingKey ? 'Edit API key' : 'Create API key')}
                    >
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
                              step={getEditableQuotaStep()}
                              value={quotaUnitsToEditableAmount(
                                keyGrant.remain_quota
                              )}
                              onChange={(event) =>
                                setKeyGrant({
                                  ...keyGrant,
                                  remain_quota: parseQuotaFromDollars(
                                    Number(event.target.value)
                                  ),
                                })
                              }
                            />
                          </div>
                          <div>
                            <Label>{t('Expiration Time')}</Label>
                            <ApiKeyExpiryField
                              key={editingKey ?? 'new'}
                              value={
                                keyGrant.expired_time > 0
                                  ? new Date(keyGrant.expired_time * 1000)
                                  : null
                              }
                              currentExpiry={
                                keyGrant.expired_time > 0
                                  ? new Date(keyGrant.expired_time * 1000)
                                  : null
                              }
                              onChange={(date) =>
                                setKeyGrant({
                                  ...keyGrant,
                                  expired_time: date
                                    ? Math.floor(date.getTime() / 1000)
                                    : -1,
                                })
                              }
                            />
                          </div>
                          <div>
                            <TeamKeyGroupField
                              value={keyGrant.group}
                              disabled={mutation.isPending}
                              onChange={(group) => {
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
                              unlimited_quota:
                                event.target.value === 'unlimited',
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
                            keyGrant.model_limits_enabled
                              ? 'enabled'
                              : 'disabled'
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
                            disabled={
                              mutation.isPending || !keyGrant.name.trim()
                            }
                            onClick={saveKey}
                          >
                            {t(editingKey ? 'Save changes' : 'Create API key')}
                          </Button>
                          {editingKey && (
                            <Button
                              variant='ghost'
                              onClick={() => {
                                setKeyOpen(false)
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
                    </Dialog>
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
                      <Label htmlFor='team-new-owner'>{t('New owner')}</Label>
                      <NativeSelect
                        id='team-new-owner'
                        value={targetOwner}
                        onChange={(event) => setTargetOwner(event.target.value)}
                      >
                        <NativeSelectOption value=''>
                          {t('Select a member')}
                        </NativeSelectOption>
                        {(members.data ?? [])
                          .filter(
                            (member) =>
                              member.user_id !== userID &&
                              member.status === 'active'
                          )
                          .map((member) => (
                            <NativeSelectOption
                              key={member.user_id}
                              value={member.user_id}
                            >
                              {member.display_name ||
                                member.username ||
                                t('User #{{id}}', { id: member.user_id })}
                            </NativeSelectOption>
                          ))}
                      </NativeSelect>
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
          onOpenChange={(open) => {
            if (!mutation.isPending) setCreateOpen(open)
          }}
          title={t('Create team')}
          description={t('Create a team to share a wallet and API keys')}
        >
          <TeamSettingsForm
            pending={mutation.isPending}
            onSubmit={(values) =>
              void run({
                method: 'post',
                path: '',
                body: {
                  name: values.name,
                  description: values.description,
                  max_members: values.max_members,
                  max_keys: values.max_keys,
                  allow_member_keys: values.allow_member_keys,
                },
              })
            }
          />
        </Dialog>
        <Dialog
          open={joinOpen}
          onOpenChange={(open) => {
            if (!mutation.isPending) {
              setJoinOpen(open)
              if (!open) setInviteToken('')
            }
          }}
          title={t('Join team')}
          description={t(
            'Paste the invitation token shared by a team manager.'
          )}
          contentClassName='sm:max-w-md'
          headerClassName='pr-8'
          descriptionClassName='leading-relaxed'
          footer={
            <>
              <Button
                type='button'
                variant='outline'
                disabled={mutation.isPending}
                onClick={() => {
                  setJoinOpen(false)
                  setInviteToken('')
                }}
              >
                {t('Cancel')}
              </Button>
              <Button
                type='button'
                disabled={
                  mutation.isPending ||
                  !/^[a-f0-9]{64}$/i.test(inviteToken.trim())
                }
                onClick={() =>
                  void run({
                    method: 'post',
                    path: '/invitations/accept',
                    body: { token: inviteToken.trim() },
                  })
                }
              >
                {t('Join team')}
              </Button>
            </>
          }
        >
          <Field className='min-w-0'>
            <FieldLabel htmlFor='team-invite-token'>
              {t('Invitation token')}
            </FieldLabel>
            <Textarea
              id='team-invite-token'
              rows={3}
              className='min-h-24 resize-none font-mono text-sm leading-6 break-all'
              value={inviteToken}
              onChange={(event) => setInviteToken(event.target.value)}
              autoComplete='off'
              autoCapitalize='none'
              spellCheck={false}
            />
          </Field>
        </Dialog>
        <Dialog
          open={newSecret !== null}
          onOpenChange={(open) => {
            if (!open) setNewSecret(null)
          }}
          title={t('Copy before closing')}
          description={t(
            secretKind === 'invitation'
              ? 'Share this invitation token with the person joining your team.'
              : 'This secret is shown only once'
          )}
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
