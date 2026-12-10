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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { Dialog } from '@/components/dialog'
import { SectionPageLayout } from '@/components/layout'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { formatQuota } from '@/lib/format'

import type {
  Subsite,
  SubsiteAction,
  SubsiteApplication,
  SubsiteDistribution,
  SubsiteDomain,
} from './api'
import { AdminSubsiteOpening } from './application/admin-opening'
import { SubsiteFulfillmentSummary } from './application/fulfillment'
import { SubsiteOpeningPolicy } from './application/policy'
import { ResourceState, SubsiteList } from './components/resource-table'
import { SubsiteTickets } from './content/tickets'
import { useSubsiteAction } from './hooks/use-subsite-action'
import { useSubsiteResource } from './hooks/use-subsite-resource'
import { SubsiteSecurityPanel } from './security'

type Actions = ReturnType<typeof useSubsiteAction>

export function AdminSubsites() {
  const { t } = useTranslation()
  const actions = useSubsiteAction()
  const [tab, setTab] = useState('sites')
  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>
        {t('Subsite management')}
      </SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <Button
          disabled={actions.busy}
          onClick={() =>
            actions.open({
              title: 'Create subsite',
              fields: [
                {
                  name: 'owner_user_id',
                  label: 'Main-site owner user ID',
                  type: 'number',
                  min: 1,
                  max: Number.MAX_SAFE_INTEGER,
                  required: true,
                },
                { name: 'site_name', label: 'Site name', required: true },
              ],
              build: (values) => ({
                method: 'post',
                path: '/admin/subsites',
                body: {
                  owner_user_id: Number(values.owner_user_id),
                  site_name: values.site_name,
                },
                authorization: {
                  subsite_id: 0,
                  action: 'create',
                  target_id: Number(values.owner_user_id),
                  revision: 0,
                },
              }),
            })
          }
        >
          {t('Create subsite')}
        </Button>
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <Tabs value={tab} onValueChange={(value) => setTab(String(value))}>
          <TabsList variant='line'>
            <TabsTrigger value='sites'>{t('Subsites')}</TabsTrigger>
            <TabsTrigger value='applications'>{t('Applications')}</TabsTrigger>
            <TabsTrigger value='opening'>{t('Opening rules')}</TabsTrigger>
            <TabsTrigger value='distribution'>
              {t('Distribution groups')}
            </TabsTrigger>
          </TabsList>
          <TabsContent value='sites'>
            {tab === 'sites' && <AdminSites actions={actions} />}
          </TabsContent>
          <TabsContent value='applications'>
            {tab === 'applications' && <AdminApplications actions={actions} />}
          </TabsContent>
          <TabsContent value='opening'>
            {tab === 'opening' && <SubsiteOpeningPolicy actions={actions} />}
          </TabsContent>
          <TabsContent value='distribution'>
            {tab === 'distribution' && <AdminDistribution actions={actions} />}
          </TabsContent>
        </Tabs>
        {actions.dialogs}
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}

function AdminSites({ actions }: { actions: Actions }) {
  const { t } = useTranslation()
  const [security, setSecurity] = useState<Subsite | null>(null)
  const [domains, setDomains] = useState<Subsite | null>(null)
  const [tickets, setTickets] = useState<Subsite | null>(null)
  const policy = (site: Subsite) =>
    actions.open({
      title: 'Subsite policy',
      fields: [
        {
          name: 'max_markup_ratio',
          label: 'Maximum group rate multiplier',
          type: 'number',
          min: 1,
          max: 100,
          value: String(site.max_markup_ratio),
          required: true,
        },
        {
          name: 'commission_freeze_days',
          label: 'Commission freeze days',
          type: 'number',
          min: 0,
          max: 365,
          value: String(site.commission_freeze_days),
          required: true,
        },
        {
          name: 'daily_transfer_limit',
          label: 'Daily transfer limit in quota units',
          type: 'number',
          min: 1,
          max: Number.MAX_SAFE_INTEGER,
          value: String(site.daily_transfer_limit),
          required: true,
        },
        {
          name: 'rebate_mode',
          label: 'Rebate mode',
          value: site.rebate_mode,
          options: [
            { value: 'spread_only', label: 'Usage spread only' },
            { value: 'hybrid', label: 'Usage spread and referral rebate' },
          ],
        },
        {
          name: 'auto_approve_domains',
          label: 'Activate fully verified domains automatically',
          value: String(site.auto_approve_domains),
          options: [
            { value: 'true', label: 'Enabled' },
            { value: 'false', label: 'Disabled' },
          ],
        },
        {
          name: 'admin_note',
          label: 'Admin note',
          type: 'textarea',
          value: site.admin_note,
        },
      ],
      build: (values) => ({
        method: 'put',
        path: `/admin/subsites/${site.id}/policy`,
        body: {
          revision: site.revision,
          max_markup_ratio: Number(values.max_markup_ratio),
          commission_freeze_days: Number(values.commission_freeze_days),
          daily_transfer_limit: Number(values.daily_transfer_limit),
          rebate_mode: values.rebate_mode,
          auto_approve_domains: values.auto_approve_domains === 'true',
          admin_note: values.admin_note,
        },
        authorization: {
          subsite_id: site.id,
          action: 'policy',
          target_id: 0,
          revision: site.revision,
        },
      }),
    })
  const lifecycle = (site: Subsite) =>
    actions.open({
      title: 'Change subsite status',
      description:
        'Closing a subsite is permanent. Users and financial records remain isolated in their original tenant.',
      fields: [
        {
          name: 'status',
          label: 'Status',
          value: site.status,
          options: [
            { value: 'active', label: 'Active' },
            { value: 'suspended', label: 'Suspended' },
            { value: 'closed', label: 'Closed' },
          ],
        },
        { name: 'reason', label: 'Reason', type: 'textarea', required: true },
      ],
      build: (values) => ({
        method: 'put',
        path: `/admin/subsites/${site.id}/lifecycle`,
        body: {
          revision: site.revision,
          status: values.status,
          reason: values.reason,
        },
        authorization: {
          subsite_id: site.id,
          action: 'lifecycle',
          target_id: 0,
          revision: site.revision,
        },
      }),
    })
  return (
    <>
      <SubsiteList<Subsite>
        path='/admin/subsites'
        columns={[
          {
            id: 'name',
            header: t('Subsite'),
            cell: (site) => (
              <div>
                {site.site_name}
                <p className='text-muted-foreground text-xs'>#{site.id}</p>
              </div>
            ),
          },
          {
            id: 'owner',
            header: t('Owner user ID'),
            cell: (site) => site.owner_user_id,
          },
          {
            id: 'status',
            header: t('Status'),
            cell: (site) => (
              <Badge
                variant={site.status === 'active' ? 'secondary' : 'destructive'}
              >
                {t(site.status)}
              </Badge>
            ),
          },
          {
            id: 'opening',
            header: t('Opening progress'),
            cell: (site) => (
              <SubsiteFulfillmentSummary fulfillment={site.fulfillment} />
            ),
          },
          {
            id: 'freeze',
            header: t('Commission freeze days'),
            cell: (site) => site.commission_freeze_days,
          },
          {
            id: 'limit',
            header: t('Daily transfer limit'),
            cell: (site) => formatQuota(site.daily_transfer_limit),
          },
          {
            id: 'actions',
            header: t('Actions'),
            cell: (site) => (
              <div className='flex flex-wrap gap-1'>
                <AdminSubsiteOpening site={site} actions={actions} />
                <Button
                  size='sm'
                  variant='outline'
                  disabled={actions.busy || site.status === 'closed'}
                  onClick={() => policy(site)}
                >
                  {t('Policy')}
                </Button>
                <Button
                  size='sm'
                  variant='outline'
                  disabled={actions.busy || site.status === 'closed'}
                  onClick={() => lifecycle(site)}
                >
                  {t('Status')}
                </Button>
                <Button
                  size='sm'
                  variant='outline'
                  onClick={() => setDomains(site)}
                >
                  {t('Domains')}
                </Button>
                <Button
                  size='sm'
                  variant='outline'
                  onClick={() => setSecurity(site)}
                >
                  {t('Security')}
                </Button>
                <Button
                  size='sm'
                  variant='outline'
                  onClick={() => setTickets(site)}
                >
                  {t('Support tickets')}
                </Button>
              </div>
            ),
          },
        ]}
      />
      <Dialog
        open={Boolean(security)}
        onOpenChange={(open) => {
          if (!open) setSecurity(null)
        }}
        title={t('Subsite security controls')}
        contentClassName='sm:max-w-2xl'
      >
        {security && (
          <SubsiteSecurityPanel
            key={security.id}
            siteId={security.id}
            onAction={actions.run}
            admin
          />
        )}
      </Dialog>
      <Dialog
        open={Boolean(domains)}
        onOpenChange={(open) => {
          if (!open) setDomains(null)
        }}
        title={t('Subsite domain activation')}
        contentClassName='sm:max-w-2xl'
      >
        {domains && (
          <AdminDomains key={domains.id} site={domains} actions={actions} />
        )}
      </Dialog>
      <Dialog
        open={Boolean(tickets)}
        onOpenChange={(open) => {
          if (!open) setTickets(null)
        }}
        title={t('Subsite support tickets')}
        contentClassName='sm:max-w-3xl'
      >
        {tickets && (
          <SubsiteTickets
            key={tickets.id}
            siteId={tickets.id}
            active={tickets.status === 'active'}
            actions={actions}
            admin
          />
        )}
      </Dialog>
    </>
  )
}

function AdminApplications({ actions }: { actions: Actions }) {
  const { t } = useTranslation()
  const review = (row: SubsiteApplication, approve: boolean) =>
    actions.open({
      title: approve ? 'Approve application' : 'Reject application',
      fields: [
        {
          name: 'note',
          label: 'Review note',
          type: 'textarea',
          required: !approve,
        },
      ],
      build: (values) => ({
        method: 'post',
        path: `/admin/subsites/applications/${row.id}/review`,
        body: { approve, note: values.note },
        authorization: {
          subsite_id: 0,
          action: 'review',
          target_id: row.id,
          revision: 0,
        },
      }),
    })
  return (
    <SubsiteList<SubsiteApplication>
      path='/admin/subsites/applications'
      columns={[
        { id: 'site', header: t('Site name'), cell: (row) => row.site_name },
        { id: 'user', header: t('User ID'), cell: (row) => row.user_id },
        {
          id: 'reason',
          header: t('Application reason'),
          cell: (row) => row.reason,
        },
        { id: 'status', header: t('Status'), cell: (row) => t(row.status) },
        {
          id: 'opening',
          header: t('Opening progress'),
          cell: (row) => (
            <SubsiteFulfillmentSummary fulfillment={row.fulfillment} />
          ),
        },
        {
          id: 'fee',
          header: t('Opening fee'),
          cell: (row) => {
            if (row.fee_quota === undefined) return '—'
            if (row.fee_quota === 0) return t('No opening fee')
            let label = t('Opening fee paid')
            if (row.fee_refunded_at) {
              label = t('Opening fee refunded')
            } else if (row.status === 'rejected') {
              label = t('Opening fee refund pending')
            }
            return (
              <span>
                {label} ·{' '}
                <span className='tabular-nums'>
                  {formatQuota(row.fee_quota)}
                </span>
              </span>
            )
          },
        },
        {
          id: 'review',
          header: t('Review note'),
          cell: (row) => row.review_note,
        },
        {
          id: 'actions',
          header: t('Actions'),
          cell: (row) => (
            <div className='flex gap-1'>
              <Button
                size='sm'
                variant='outline'
                disabled={actions.busy || row.status !== 'pending'}
                onClick={() => review(row, true)}
              >
                {t('Approve')}
              </Button>
              <Button
                size='sm'
                variant='outline'
                disabled={actions.busy || row.status !== 'pending'}
                onClick={() => review(row, false)}
              >
                {t('Reject')}
              </Button>
            </div>
          ),
        },
      ]}
    />
  )
}

function AdminDistribution({ actions }: { actions: Actions }) {
  const { t } = useTranslation()
  const query = useSubsiteResource<SubsiteDistribution[]>(
    '/admin/subsites/distribution'
  )
  const groups = useSubsiteResource<string[]>('/group/')
  const edit = (row?: SubsiteDistribution) =>
    actions.open({
      title: 'Distribution group',
      fields: [
        ...(row
          ? []
          : [
              {
                name: 'route',
                label: 'Group',
                options: (groups.data ?? [])
                  .filter(
                    (group) => group !== 'auto' && !group.includes(':ch-')
                  )
                  .map((group) => ({ value: group, label: group })),
                required: true,
              },
            ]),
        {
          name: 'min_rate_multiplier',
          label: 'Wholesale floor multiplier',
          value: String(row?.min_rate_multiplier ?? 1),
          type: 'number',
          min: 0.0001,
          max: 999999,
          required: true,
        },
        {
          name: 'enabled',
          label: 'Distribution enabled',
          value: String(row?.enabled ?? true),
          options: [
            { value: 'true', label: 'Enabled' },
            { value: 'false', label: 'Disabled' },
          ],
        },
      ],
      build: (values) => ({
        method: 'put',
        path: '/admin/subsites/distribution',
        body: {
          route: row?.route ?? values.route,
          min_rate_multiplier: Number(values.min_rate_multiplier),
          enabled: values.enabled === 'true',
        },
        authorization: {
          subsite_id: 0,
          action: 'distribution',
          target_id: 0,
          revision: 0,
        },
      }),
    })
  return (
    <ResourceState query={query}>
      <div className='space-y-4'>
        <div className='flex flex-wrap items-center justify-between gap-3'>
          <p className='text-muted-foreground'>
            {t(
              'Disabling distribution immediately removes that route from every subsite, including existing keys and automatic routing.'
            )}
          </p>
          <Button
            disabled={actions.busy || groups.isPending || groups.isError}
            onClick={() => edit()}
          >
            {t('Add distribution group')}
          </Button>
        </div>
        <StaticDataTable
          data={query.data ?? []}
          getRowKey={(row) => row.route}
          emptyContent={t('No Data')}
          columns={[
            { id: 'route', header: t('Group route'), cell: (row) => row.route },
            {
              id: 'floor',
              header: t('Wholesale floor multiplier'),
              cell: (row) => row.min_rate_multiplier,
            },
            {
              id: 'status',
              header: t('Status'),
              cell: (row) => t(row.enabled ? 'Enabled' : 'Disabled'),
            },
            {
              id: 'actions',
              header: t('Actions'),
              cell: (row) => (
                <Button
                  size='sm'
                  variant='outline'
                  disabled={actions.busy}
                  onClick={() => edit(row)}
                >
                  {t('Edit')}
                </Button>
              ),
            },
          ]}
        />
      </div>
    </ResourceState>
  )
}

function AdminDomains({ site, actions }: { site: Subsite; actions: Actions }) {
  const { t } = useTranslation()
  const query = useSubsiteResource<SubsiteDomain[]>(
    `/admin/subsites/${site.id}/domains`
  )
  const change = (row: SubsiteDomain): SubsiteAction => ({
    method: 'post',
    path: `/admin/subsites/${site.id}/domains/${row.id}/status`,
    body: { active: row.status !== 'active' },
    authorization: {
      subsite_id: site.id,
      action: 'domain_status',
      target_id: row.id,
      revision: 0,
    },
  })
  return (
    <ResourceState query={query}>
      <StaticDataTable
        data={query.data ?? []}
        getRowKey={(row) => row.id}
        emptyContent={t('No Data')}
        columns={[
          { id: 'name', header: t('Domain'), cell: (row) => row.domain },
          {
            id: 'proof',
            header: t('Verification'),
            cell: (row) => (
              <span>
                TXT {row.dns_verified_at ? '✓' : '—'} · CNAME{' '}
                {row.cname_verified_at ? '✓' : '—'} · HTTPS {row.cert_status}
              </span>
            ),
          },
          { id: 'status', header: t('Status'), cell: (row) => t(row.status) },
          {
            id: 'action',
            header: t('Actions'),
            cell: (row) => (
              <Button
                size='sm'
                variant='outline'
                disabled={
                  actions.busy ||
                  site.status !== 'active' ||
                  (row.status !== 'active' &&
                    (!row.dns_verified_at ||
                      !row.cname_verified_at ||
                      row.cert_status !== 'valid'))
                }
                onClick={() => actions.confirm(change(row))}
              >
                {t(row.status === 'active' ? 'Deactivate' : 'Activate')}
              </Button>
            ),
          },
        ]}
      />
    </ResourceState>
  )
}
