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
import { ArrowRight, Mail, Users } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { formatNumber, formatQuota, formatTimestamp } from '@/lib/format'

import {
  TEAM_ROLE_LABELS,
  TEAM_STATUS_LABELS,
  type Team,
  type TeamInvitation,
} from './api'

export function TeamOverview(props: {
  teams: Team[]
  invitations: TeamInvitation[]
  userID?: number
  loading: boolean
  failed: boolean
  invitationsFailed: boolean
  pending: boolean
  onOpen: (id: number) => void
  onRetry: () => void
  onRetryInvitations: () => void
  onInvitation: (id: number, action: 'accept' | 'decline') => void
}) {
  const { t } = useTranslation()
  if (props.loading) return <LoadingState />
  if (props.failed) {
    return (
      <ErrorState title={t('Failed to load teams')} onRetry={props.onRetry} />
    )
  }
  return (
    <div className='space-y-6'>
      {props.invitationsFailed && (
        <ErrorState
          className='min-h-36'
          title={t('Failed to load invitations')}
          onRetry={props.onRetryInvitations}
        />
      )}
      {props.invitations.length > 0 && (
        <section aria-label={t('Pending invitations')} className='space-y-3'>
          <h2 className='flex items-center gap-2 text-sm font-medium'>
            <Mail className='size-4' aria-hidden='true' />
            {t('Pending invitations')}
            <Badge variant='outline'>
              {formatNumber(props.invitations.length)}
            </Badge>
          </h2>
          <div className='grid min-w-0 gap-3 lg:grid-cols-2'>
            {props.invitations.map((invitation) => (
              <Card key={invitation.id}>
                <CardHeader>
                  <CardTitle className='wrap-anywhere'>
                    {invitation.team_name ||
                      t('Team #{{id}}', { id: invitation.team_id })}
                  </CardTitle>
                  <CardDescription>
                    {t('Role')}:{' '}
                    {t(
                      TEAM_ROLE_LABELS[
                        invitation.role as keyof typeof TEAM_ROLE_LABELS
                      ] || 'Member'
                    )}{' '}
                    · {t('Expires')}: {formatTimestamp(invitation.expires_time)}
                  </CardDescription>
                </CardHeader>
                <CardFooter className='justify-end gap-2'>
                  <Button
                    variant='ghost'
                    disabled={props.pending}
                    onClick={() => props.onInvitation(invitation.id, 'decline')}
                  >
                    {t('Decline')}
                  </Button>
                  <Button
                    variant='outline'
                    disabled={props.pending}
                    onClick={() => props.onInvitation(invitation.id, 'accept')}
                  >
                    {t('Accept')}
                  </Button>
                </CardFooter>
              </Card>
            ))}
          </div>
        </section>
      )}
      {props.teams.length === 0 ? (
        <EmptyState
          icon={Users}
          title={t('No teams yet')}
          description={t('Create a team to share a wallet and API keys')}
          bordered
        />
      ) : (
        <section
          aria-label={t('My teams')}
          className='grid min-w-0 gap-4 md:grid-cols-2 xl:grid-cols-3'
        >
          {props.teams.map((team) => (
            <Card key={team.id} className='min-w-0'>
              <CardHeader>
                <div className='mb-2 flex flex-wrap items-center gap-2'>
                  <span className='bg-muted/40 flex size-8 items-center justify-center rounded-md border'>
                    <Users className='size-4' aria-hidden='true' />
                  </span>
                  <Badge variant='outline'>
                    {t(
                      TEAM_ROLE_LABELS[
                        team.my_role ||
                          (team.owner_id === props.userID ? 'owner' : 'member')
                      ]
                    )}
                  </Badge>
                  <Badge
                    variant={team.status === 'active' ? 'outline' : 'warning'}
                  >
                    {t(TEAM_STATUS_LABELS[team.status] || 'Disabled')}
                  </Badge>
                </div>
                <CardTitle className='wrap-anywhere'>{team.name}</CardTitle>
                {team.description && (
                  <CardDescription className='line-clamp-2 wrap-anywhere'>
                    {team.description}
                  </CardDescription>
                )}
              </CardHeader>
              <CardContent className='flex-1'>
                <dl className='grid grid-cols-2 gap-x-4 gap-y-3'>
                  <div>
                    <dt className='text-muted-foreground text-xs'>
                      {t('Team balance')}
                    </dt>
                    <dd className='mt-1 text-lg font-semibold tabular-nums'>
                      {formatQuota(team.quota)}
                    </dd>
                  </div>
                  <div>
                    <dt className='text-muted-foreground text-xs'>
                      {t('My usage')}
                    </dt>
                    <dd className='mt-1 text-lg font-semibold tabular-nums'>
                      {team.my_used_quota == null
                        ? '—'
                        : formatQuota(team.my_used_quota)}
                    </dd>
                  </div>
                  <div>
                    <dt className='text-muted-foreground text-xs'>
                      {t('Members')}
                    </dt>
                    <dd className='mt-1 tabular-nums'>
                      {team.member_count == null
                        ? formatNumber(team.max_members)
                        : `${formatNumber(team.member_count)} / ${formatNumber(team.max_members)}`}
                    </dd>
                  </div>
                  <div>
                    <dt className='text-muted-foreground text-xs'>
                      {t('My quota limit')}
                    </dt>
                    <dd className='mt-1 tabular-nums'>
                      {team.my_quota_limit
                        ? formatQuota(team.my_quota_limit)
                        : t('Unlimited')}
                    </dd>
                  </div>
                </dl>
                <p className='text-muted-foreground mt-4 border-t pt-3 text-xs'>
                  {t(
                    team.allow_member_keys
                      ? 'Members can create API keys'
                      : 'Only team managers can create API keys'
                  )}
                </p>
              </CardContent>
              <CardFooter>
                <Button
                  className='w-full justify-between'
                  variant='outline'
                  aria-label={t('Open {{name}} workspace', { name: team.name })}
                  disabled={props.pending}
                  onClick={() => props.onOpen(team.id)}
                >
                  {t('Open workspace')}
                  <ArrowRight className='size-4' aria-hidden='true' />
                </Button>
              </CardFooter>
            </Card>
          ))}
        </section>
      )}
    </div>
  )
}
