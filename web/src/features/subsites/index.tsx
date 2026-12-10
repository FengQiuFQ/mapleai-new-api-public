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
import { useQueryClient } from '@tanstack/react-query'
import { useCallback, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { StaticDataTable } from '@/components/data-table'
import { Dialog } from '@/components/dialog'
import { SectionPageLayout } from '@/components/layout'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { formatQuota } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'

import {
  subsiteRead,
  type Subsite,
  type SubsiteActionName,
  type SubsiteAudit,
  type SubsiteCommission,
  type SubsiteDistribution,
  type SubsiteDomain,
  type SubsiteGroup,
  type SubsiteRedeem,
  type SubsiteTransfer,
  type SubsiteUser,
  type SubsiteUserAccess,
  type SubsiteWallet,
} from './api'
import { SubsiteApplicationSection } from './application'
import { SubsiteFulfillmentPanel } from './application/fulfillment'
import { SelfOperatedChannelsSection } from './channels'
import type { SubsiteField } from './components/action-form'
import { ResourceState, SubsiteList } from './components/resource-table'
import { SubsiteAnnouncements } from './content/announcements'
import { SubsiteTickets } from './content/tickets'
import { useOperationLifetime } from './hooks/use-operation-lifetime'
import { useSubsiteAction } from './hooks/use-subsite-action'
import {
  useSubsiteQueryScope,
  useSubsiteResource,
} from './hooks/use-subsite-resource'
import { SubsiteOrders } from './orders'
import { SubsiteSecurityPanel } from './security'
import { SubsiteUsage } from './usage'

type Actions = ReturnType<typeof useSubsiteAction>
type SectionProps = { site: Subsite; actions: Actions }
const boolOptions = [
  { value: 'true', label: 'Enabled' },
  { value: 'false', label: 'Disabled' },
]
const boolField = (
  name: string,
  label: string,
  value: boolean
): SubsiteField => ({ name, label, value: String(value), options: boolOptions })
const numberField = (
  name: string,
  label: string,
  value: number,
  min = 0,
  max = 999999
): SubsiteField => ({
  name,
  label,
  value: String(value),
  type: 'number',
  integer: !['rate_multiplier', 'rate', 'pricing_value'].includes(name),
  required: true,
  min,
  max,
})
const proof = (
  site: Subsite,
  action: SubsiteActionName,
  target = 0,
  revision = 0
) => ({ subsite_id: site.id, action, target_id: target, revision })

export function Subsites() {
  const { t } = useTranslation()
  const client = useQueryClient()
  const scope = useSubsiteQueryScope()
  const query = useSubsiteResource<Subsite | null>('/subsite/mine')
  const actions = useSubsiteAction()
  const site = query.data
  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>
        {site ? t('My subsite') : t('Open a subsite')}
      </SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <Button
          variant='outline'
          onClick={() =>
            void client.invalidateQueries({ queryKey: ['subsites'] })
          }
          disabled={query.isFetching}
        >
          {t('Refresh')}
        </Button>
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <ResourceState query={query}>
          {site ? (
            <SubsiteConsole site={site} actions={actions} />
          ) : (
            <SubsiteApplicationSection
              key={JSON.stringify(scope)}
              actions={actions}
            />
          )}
        </ResourceState>
        {actions.dialogs}
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}

function SubsiteConsole({ site, actions }: SectionProps) {
  const { t } = useTranslation()
  const [tab, setTab] = useState('overview')
  const labels = {
    overview: 'Overview',
    brand: 'Brand settings',
    domains: 'Domains',
    groups: 'Groups',
    users: 'Users',
    wallet: 'Commission and transfers',
    codes: 'Redemption Codes',
    channels: 'Self-operated channels',
    security: 'Security settings',
    announcements: 'Announcements',
    tickets: 'Support tickets',
    usage: 'Usage',
    orders: 'Orders',
    audit: 'Audit logs',
  }
  return (
    <div className='space-y-4'>
      <div className='flex flex-wrap items-center gap-3'>
        <h3 className='text-lg font-semibold'>{site.site_name}</h3>
        <Badge variant={site.status === 'active' ? 'secondary' : 'destructive'}>
          {t(site.status)}
        </Badge>
      </div>
      {site.status !== 'active' && (
        <p role='status' className='text-muted-foreground text-sm'>
          {t(
            'This subsite is inactive. Configuration and financial changes require an active subsite.'
          )}
        </p>
      )}
      <Tabs value={tab} onValueChange={(value) => setTab(String(value))}>
        <div className='overflow-x-auto'>
          <TabsList variant='line'>
            {Object.entries(labels).map(([key, label]) => (
              <TabsTrigger key={key} value={key}>
                {t(label)}
              </TabsTrigger>
            ))}
          </TabsList>
        </div>
        <TabsContent value='overview'>
          {tab === 'overview' && (
            <div className='flex flex-col gap-4'>
              <SubsiteFulfillmentPanel
                fulfillment={site.fulfillment}
                onConfigureDomain={() => setTab('domains')}
                onConfigureGroups={() => setTab('groups')}
              />
              <OverviewSection site={site} />
            </div>
          )}
        </TabsContent>
        <TabsContent value='brand'>
          {tab === 'brand' && <BrandSection site={site} actions={actions} />}
        </TabsContent>
        <TabsContent value='domains'>
          {tab === 'domains' && (
            <DomainsSection site={site} actions={actions} />
          )}
        </TabsContent>
        <TabsContent value='groups'>
          {tab === 'groups' && <GroupsSection site={site} actions={actions} />}
        </TabsContent>
        <TabsContent value='users'>
          {tab === 'users' && <UsersSection site={site} actions={actions} />}
        </TabsContent>
        <TabsContent value='wallet'>
          {tab === 'wallet' && <WalletSection site={site} actions={actions} />}
        </TabsContent>
        <TabsContent value='codes'>
          {tab === 'codes' && <RedeemSection site={site} actions={actions} />}
        </TabsContent>
        <TabsContent value='channels'>
          {tab === 'channels' && (
            <SelfOperatedChannelsSection subsiteId={site.id} />
          )}
        </TabsContent>
        <TabsContent value='security'>
          {tab === 'security' && (
            <SubsiteSecurityPanel siteId={site.id} onAction={actions.run} />
          )}
        </TabsContent>
        <TabsContent value='audit'>
          {tab === 'audit' && <AuditSection />}
        </TabsContent>
        <TabsContent value='announcements'>
          {tab === 'announcements' && (
            <SubsiteAnnouncements
              active={site.status === 'active'}
              actions={actions}
            />
          )}
        </TabsContent>
        <TabsContent value='tickets'>
          {tab === 'tickets' && (
            <SubsiteTickets
              siteId={site.id}
              active={site.status === 'active'}
              actions={actions}
            />
          )}
        </TabsContent>
        <TabsContent value='usage'>
          {tab === 'usage' && <SubsiteUsage siteId={site.id} />}
        </TabsContent>
        <TabsContent value='orders'>
          {tab === 'orders' && (
            <SubsiteOrders siteId={site.id} active={site.status === 'active'} />
          )}
        </TabsContent>
      </Tabs>
    </div>
  )
}

function OverviewSection({ site }: { site: Subsite }) {
  const { t } = useTranslation()
  const query = useSubsiteResource<{ total_users: number }>(
    '/subsite-admin/overview'
  )
  return (
    <ResourceState query={query}>
      <dl className='grid gap-x-8 gap-y-4 rounded-lg border p-5 sm:grid-cols-3'>
        <div>
          <dt className='text-muted-foreground'>{t('Users')}</dt>
          <dd className='text-xl font-semibold'>
            {query.data?.total_users ?? 0}
          </dd>
        </div>
        <div>
          <dt className='text-muted-foreground'>
            {t('Commission freeze days')}
          </dt>
          <dd className='text-xl font-semibold'>
            {site.commission_freeze_days}
          </dd>
        </div>
        <div>
          <dt className='text-muted-foreground'>{t('Daily transfer limit')}</dt>
          <dd className='text-xl font-semibold'>
            {formatQuota(site.daily_transfer_limit)}
          </dd>
        </div>
      </dl>
      <p className='text-muted-foreground mt-4 text-sm'>
        {t(
          'Publish a verified domain, configure group prices, then let users create scoped API keys on that domain.'
        )}
      </p>
    </ResourceState>
  )
}

function BrandSection({ site, actions }: SectionProps) {
  const { t } = useTranslation()
  const edit = () =>
    actions.open({
      title: 'Brand settings',
      fields: [
        {
          name: 'site_name',
          label: 'Site name',
          value: site.site_name,
          required: true,
        },
        {
          name: 'site_subtitle',
          label: 'Site subtitle',
          value: site.site_subtitle,
        },
        {
          name: 'logo_url',
          label: 'Logo URL',
          value: site.logo_url,
          type: 'url',
        },
        {
          name: 'contact_url',
          label: 'Support URL',
          value: site.contact_url,
          type: 'url',
        },
        { name: 'footer_text', label: 'Footer text', value: site.footer_text },
        {
          name: 'model_plaza_description',
          label: 'Model plaza description',
          value: site.model_plaza_description,
          type: 'textarea',
        },
        boolField(
          'show_main_announcements',
          'Show platform announcements',
          site.show_main_announcements
        ),
        boolField(
          'show_self_operated_monitor',
          'Show self-operated monitor',
          site.show_self_operated_monitor
        ),
        boolField(
          'usage_ranking_public_enabled',
          'Publish usage rankings',
          site.usage_ranking_public_enabled
        ),
      ],
      build: (values) => ({
        method: 'put',
        path: '/subsite-admin/brand',
        body: {
          ...values,
          revision: site.revision,
          show_main_announcements: values.show_main_announcements === 'true',
          show_self_operated_monitor:
            values.show_self_operated_monitor === 'true',
          usage_ranking_public_enabled:
            values.usage_ranking_public_enabled === 'true',
        },
      }),
    })
  return (
    <div className='space-y-4'>
      <div className='flex items-center justify-between gap-3'>
        <p className='text-muted-foreground'>
          {t(
            'Your public identity is displayed on the verified subsite domain.'
          )}
        </p>
        <Button
          onClick={edit}
          disabled={site.status !== 'active' || actions.busy}
        >
          {t('Edit')}
        </Button>
      </div>
      <dl className='grid gap-4 rounded-lg border p-4 sm:grid-cols-2'>
        {[
          ['Site name', site.site_name],
          ['Site subtitle', site.site_subtitle],
          ['Logo URL', site.logo_url],
          ['Support URL', site.contact_url],
          ['Footer text', site.footer_text],
          ['Model plaza description', site.model_plaza_description],
        ].map(([label, value]) => (
          <div key={label}>
            <dt className='text-muted-foreground'>{t(label)}</dt>
            <dd className='mt-1 break-all'>{value || '—'}</dd>
          </div>
        ))}
      </dl>
    </div>
  )
}

function DomainsSection({ site, actions }: SectionProps) {
  const { t } = useTranslation()
  const query = useSubsiteResource<{
    items: SubsiteDomain[]
    txt_prefix: string
    cname_target: string
  }>('/subsite-admin/domains')
  const disabled = actions.busy || site.status !== 'active'
  const platformManaged = query.data?.items.some((domain) => domain.managed)
  return (
    <ResourceState query={query}>
      <div className='space-y-4'>
        <div className='flex flex-wrap justify-between gap-3'>
          <p className='text-muted-foreground'>
            {platformManaged
              ? t(
                  'Your assigned domain is managed by the platform. Its availability follows the opening progress.'
                )
              : t(
                  'Add TXT ownership proof and a CNAME to the ingress below, then verify DNS and HTTPS.'
                )}
          </p>
          {!platformManaged && (
            <Button
              disabled={disabled}
              onClick={() =>
                actions.open({
                  title: 'Add domain',
                  fields: [
                    { name: 'domain', label: 'Domain', required: true },
                    boolField('primary', 'Primary domain', false),
                  ],
                  build: (values) => ({
                    method: 'post',
                    path: '/subsite-admin/domains',
                    body: {
                      domain: values.domain,
                      primary: values.primary === 'true',
                    },
                  }),
                })
              }
            >
              {t('Add domain')}
            </Button>
          )}
        </div>
        {!platformManaged && (
          <p className='text-sm'>
            {t('CNAME target')}:{' '}
            <code>
              {query.data?.cname_target || t('Ingress is not configured')}
            </code>
          </p>
        )}
        <StaticDataTable
          data={query.data?.items ?? []}
          getRowKey={(row) => row.id}
          emptyContent={t('No Data')}
          columns={[
            {
              id: 'domain',
              header: t('Domain'),
              cell: (row) => (
                <div>
                  {row.domain}
                  {row.managed && (
                    <Badge variant='outline' className='ms-2'>
                      {t('Managed domain')}
                    </Badge>
                  )}
                  {row.is_primary && (
                    <Badge variant='outline' className='ms-2'>
                      {t('Primary')}
                    </Badge>
                  )}
                  <p className='text-muted-foreground text-xs'>
                    {t(row.status)}
                  </p>
                </div>
              ),
            },
            {
              id: 'proof',
              header: t('TXT ownership proof'),
              cell: (row) =>
                row.managed ? (
                  <span className='text-muted-foreground text-xs'>
                    {t('Managed by the platform')}
                  </span>
                ) : (
                  <div className='max-w-80 text-xs break-all'>
                    <p>
                      {query.data?.txt_prefix}
                      {row.domain}
                    </p>
                    <div className='flex items-center gap-1'>
                      <code>{`maple-verify=${row.verify_token}`}</code>
                      <CopyButton value={`maple-verify=${row.verify_token}`} />
                    </div>
                  </div>
                ),
            },
            {
              id: 'status',
              header: t('Verification'),
              cell: (row) => (
                <div className='space-y-1 text-xs'>
                  <p>TXT: {t(row.dns_verified_at ? 'Verified' : 'Pending')}</p>
                  <p>
                    CNAME: {t(row.cname_verified_at ? 'Verified' : 'Pending')}
                  </p>
                  <p>HTTPS: {t(row.cert_status)}</p>
                </div>
              ),
            },
            {
              id: 'actions',
              header: t('Actions'),
              cell: (row) => (
                <div className='flex flex-wrap gap-1'>
                  {!row.managed &&
                    [
                      ['verify-dns', 'Verify TXT'],
                      ['check-cname', 'Verify CNAME'],
                      ['check-https', 'Verify HTTPS'],
                    ].map(([path, label]) => (
                      <Button
                        key={path}
                        size='sm'
                        variant='outline'
                        disabled={disabled}
                        onClick={() =>
                          void actions.run({
                            method: 'post',
                            path: `/subsite-admin/domains/${row.id}/${path}`,
                            body: {},
                          })
                        }
                      >
                        {t(label)}
                      </Button>
                    ))}
                  {!row.managed && (
                    <Button
                      size='sm'
                      variant='destructive'
                      disabled={disabled}
                      onClick={() =>
                        actions.confirm({
                          method: 'delete',
                          path: `/subsite-admin/domains/${row.id}`,
                          body: {},
                          authorization: proof(site, 'domain_delete', row.id),
                        })
                      }
                    >
                      {t('Delete')}
                    </Button>
                  )}
                </div>
              ),
            },
          ]}
        />
      </div>
    </ResourceState>
  )
}

function GroupsSection({ site, actions }: SectionProps) {
  const { t } = useTranslation()
  const query = useSubsiteResource<{ items: SubsiteGroup[]; revision: number }>(
    '/subsite-admin/groups'
  )
  const assignable = useSubsiteResource<SubsiteDistribution[]>(
    '/subsite-admin/assignable-groups'
  )
  const rows = query.data?.items ?? []
  const disabled = actions.busy || site.status !== 'active'
  const edit = (row?: SubsiteGroup) =>
    actions.open({
      title: row ? 'Edit group' : 'Add group',
      fields: [
        ...(row
          ? []
          : [
              {
                name: 'route',
                label: 'Group route',
                options: (assignable.data ?? [])
                  .filter(
                    (item) => !rows.some((group) => group.route === item.route)
                  )
                  .map((item) => ({ value: item.route, label: item.route })),
                required: true,
              },
            ]),
        {
          name: 'display_name',
          label: 'Display name',
          value: row?.display_name,
          required: true,
        },
        {
          name: 'description',
          label: 'Description',
          value: row?.description,
          type: 'textarea',
        },
        numberField(
          'rate_multiplier',
          'Group rate multiplier',
          row?.rate_multiplier ?? 1,
          0.0001
        ),
        numberField(
          'sort_order',
          'Sort order',
          row?.sort_order ?? 0,
          0,
          100000
        ),
        boolField('enabled', 'Visibility', row?.enabled ?? true),
      ],
      build: (values) => ({
        method: 'put',
        path: '/subsite-admin/groups',
        body: {
          revision: query.data?.revision,
          items: [
            {
              ...row,
              route: row?.route ?? values.route,
              display_name: values.display_name,
              description: values.description,
              rate_multiplier: Number(values.rate_multiplier),
              sort_order: Number(values.sort_order),
              enabled: values.enabled === 'true',
            },
          ],
        },
      }),
    })
  const autoSync = () => {
    const rule = site.group_auto_sync_rule
    actions.open({
      title: 'Automatic group synchronization',
      description:
        'Only new group rows are initialized. Existing manual prices are preserved.',
      fields: [
        boolField('enabled', 'Automatic synchronization', site.group_auto_sync),
        {
          name: 'visibility',
          label: 'New group visibility',
          value: rule?.visibility || 'show',
          options: [
            { value: 'show', label: 'Show' },
            { value: 'hide', label: 'Hide' },
          ],
        },
        {
          name: 'pricing_mode',
          label: 'Pricing rule',
          value: rule?.pricing_mode || 'percent',
          options: [
            { value: 'percent', label: 'Wholesale plus percent' },
            { value: 'fixed_delta', label: 'Wholesale plus fixed multiplier' },
            { value: 'floor', label: 'Wholesale floor' },
          ],
        },
        numberField(
          'pricing_value',
          'Pricing value',
          rule?.pricing_value ?? 0,
          0,
          99999900
        ),
        boolField(
          'apply_existing',
          'Initialize existing unconfigured groups',
          false
        ),
      ],
      build: (values) => ({
        method: 'put',
        path: '/subsite-admin/groups/auto-sync',
        body: {
          ...values,
          revision: site.revision,
          enabled: values.enabled === 'true',
          apply_existing: values.apply_existing === 'true',
          pricing_value: Number(values.pricing_value),
        },
        authorization: proof(site, 'autosync', 0, site.revision),
      }),
    })
  }
  return (
    <ResourceState query={query}>
      <div className='space-y-4'>
        <div className='flex flex-wrap items-center justify-between gap-3'>
          <p className='text-muted-foreground'>
            {t(
              'Public labels are separate from routing identities. Retail rates must respect the current wholesale floor.'
            )}
          </p>
          <div className='flex gap-2'>
            <Button variant='outline' disabled={disabled} onClick={autoSync}>
              {t('Automatic synchronization')}
            </Button>
            <Button
              disabled={disabled || assignable.isPending || assignable.isError}
              onClick={() => edit()}
            >
              {t('Add group')}
            </Button>
          </div>
        </div>
        <StaticDataTable
          data={rows}
          getRowKey={(row) => row.id}
          emptyContent={t('No Data')}
          columns={[
            {
              id: 'name',
              header: t('Group'),
              cell: (row) => (
                <div>
                  {row.display_name}
                  <p className='text-muted-foreground text-xs'>{row.route}</p>
                </div>
              ),
            },
            {
              id: 'rate',
              header: t('Group rate multiplier'),
              cell: (row) => row.rate_multiplier,
            },
            {
              id: 'sort',
              header: t('Sort order'),
              cell: (row) => row.sort_order,
            },
            {
              id: 'visibility',
              header: t('Visibility'),
              cell: (row) => t(row.enabled ? 'Show' : 'Hide'),
            },
            {
              id: 'edit',
              header: t('Actions'),
              cell: (row) => (
                <Button
                  size='sm'
                  variant='outline'
                  disabled={disabled}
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

function UsersSection({ site, actions }: SectionProps) {
  const { t } = useTranslation()
  const [page, setPage] = useState(1)
  const [loadingAccess, setLoadingAccess] = useState(false)
  const [ratesUser, setRatesUser] = useState<SubsiteUser | null>(null)
  const [bonusUser, setBonusUser] = useState<SubsiteUser | null>(null)
  const policyRequest = useRef<AbortController | null>(null)
  const cancelPolicy = useCallback(() => {
    policyRequest.current?.abort()
    policyRequest.current = null
  }, [])
  const lifetime = useOperationLifetime(cancelPolicy, () => {
    setLoadingAccess(false)
    setRatesUser(null)
    setBonusUser(null)
  })
  const query = useSubsiteResource<{ items: SubsiteUser[]; total: number }>(
    `/subsite-admin/users?p=${page}&page_size=25`
  )
  const groups = useSubsiteResource<{ items: SubsiteGroup[] }>(
    '/subsite-admin/groups'
  )
  const disabled = actions.busy || loadingAccess || site.status !== 'active'
  const policy = async (row: SubsiteUser) => {
    if (policyRequest.current) return
    const controller = new AbortController()
    policyRequest.current = controller
    const isCurrent = lifetime.capture()
    setLoadingAccess(true)
    try {
      const current = await subsiteRead<SubsiteUserAccess>(
        `/subsite-admin/users/${row.id}/policy`,
        controller.signal
      )
      if (!isCurrent()) return
      actions.open({
        title: 'User access policy',
        description:
          'When group restriction is enabled, an empty list blocks all groups.',
        fields: [
          boolField('restrict', 'Restrict available groups', current.restrict),
          {
            name: 'routes',
            label: 'Allowed routes, one per line',
            type: 'textarea',
            value: current.routes.join('\n'),
          },
          boolField(
            'balance_disabled',
            'Disable balance consumption',
            current.balance_disabled
          ),
        ],
        build: (values) => ({
          method: 'put',
          path: `/subsite-admin/users/${row.id}/policy`,
          body: {
            restrict: values.restrict === 'true',
            routes: values.routes
              .split(/[\n,]+/)
              .map((value) => value.trim())
              .filter(Boolean),
            balance_disabled: values.balance_disabled === 'true',
          },
          authorization: proof(site, 'user_policy', row.id),
        }),
      })
    } catch (error) {
      if (isCurrent()) handleServerError(error)
    } finally {
      if (policyRequest.current === controller) {
        policyRequest.current = null
        if (isCurrent()) setLoadingAccess(false)
      }
    }
  }
  return (
    <ResourceState query={query}>
      <StaticDataTable
        data={query.data?.items ?? []}
        getRowKey={(row) => row.id}
        emptyContent={t('No Data')}
        columns={[
          {
            id: 'user',
            header: t('User'),
            cell: (row) => (
              <div>
                {row.username}
                <p className='text-muted-foreground text-xs'>
                  #{row.id} · {row.email}
                </p>
              </div>
            ),
          },
          {
            id: 'balance',
            header: t('Balance'),
            cell: (row) => formatQuota(row.quota),
          },
          {
            id: 'used',
            header: t('Used quota'),
            cell: (row) => formatQuota(row.used_quota),
          },
          {
            id: 'status',
            header: t('Status'),
            cell: (row) => t(row.status === 1 ? 'Enabled' : 'Disabled'),
          },
          {
            id: 'actions',
            header: t('Actions'),
            cell: (row) => (
              <div className='flex flex-wrap gap-1'>
                <Button
                  size='sm'
                  variant='outline'
                  disabled={disabled}
                  onClick={() => void policy(row)}
                >
                  {t('Access policy')}
                </Button>
                <Button
                  size='sm'
                  variant='outline'
                  disabled={disabled || groups.isError || groups.isPending}
                  onClick={() => setRatesUser(row)}
                >
                  {t('Pricing')}
                </Button>
                <Button
                  size='sm'
                  variant='outline'
                  onClick={() => setBonusUser(row)}
                >
                  {t('Bonus wallet')}
                </Button>
                <Button
                  size='sm'
                  variant='outline'
                  disabled={disabled}
                  onClick={() =>
                    actions.confirm({
                      method: 'put',
                      path: `/subsite-admin/users/${row.id}/status`,
                      body: { status: row.status === 1 ? 2 : 1 },
                      authorization: proof(site, 'user_status', row.id),
                    })
                  }
                >
                  {t(row.status === 1 ? 'Disable' : 'Enable')}
                </Button>
              </div>
            ),
          },
        ]}
      />
      <div className='mt-3 flex items-center justify-end gap-2'>
        <Button
          size='sm'
          variant='outline'
          disabled={page === 1}
          onClick={() => setPage((value) => value - 1)}
        >
          {t('Previous')}
        </Button>
        <span>{page}</span>
        <Button
          size='sm'
          variant='outline'
          disabled={page * 25 >= (query.data?.total ?? 0)}
          onClick={() => setPage((value) => value + 1)}
        >
          {t('Next')}
        </Button>
      </div>
      <Dialog
        open={Boolean(ratesUser)}
        onOpenChange={(open) => {
          if (!open) setRatesUser(null)
        }}
        title={t('User group price')}
      >
        {ratesUser && (
          <UserRates
            key={ratesUser.id}
            site={site}
            user={ratesUser}
            groups={groups.data?.items ?? []}
            actions={actions}
          />
        )}
      </Dialog>
      <Dialog
        open={Boolean(bonusUser)}
        onOpenChange={(open) => {
          if (!open) setBonusUser(null)
        }}
        title={t('Bonus wallet')}
      >
        {bonusUser && (
          <UserBonus
            key={bonusUser.id}
            site={site}
            user={bonusUser}
            actions={actions}
          />
        )}
      </Dialog>
    </ResourceState>
  )
}

function UserRates({
  site,
  user,
  groups,
  actions,
}: SectionProps & { user: SubsiteUser; groups: SubsiteGroup[] }) {
  const { t } = useTranslation()
  const query = useSubsiteResource<SubsiteUserAccess>(
    `/subsite-admin/users/${user.id}/policy`
  )
  return (
    <ResourceState query={query}>
      <StaticDataTable
        data={groups.filter((group) => group.enabled)}
        getRowKey={(group) => group.id}
        emptyContent={t('No Data')}
        columns={[
          {
            id: 'group',
            header: t('Group'),
            cell: (group) => group.display_name,
          },
          {
            id: 'default',
            header: t('Group default price'),
            cell: (group) => group.rate_multiplier,
          },
          {
            id: 'user',
            header: t('User rate multiplier'),
            cell: (group) =>
              query.data?.rates.find((rate) => rate.route === group.route)
                ?.rate_multiplier ?? t('Inherited'),
          },
          {
            id: 'edit',
            header: t('Actions'),
            cell: (group) => (
              <Button
                size='sm'
                variant='outline'
                disabled={actions.busy || site.status !== 'active'}
                onClick={() => {
                  const current = query.data?.rates.find(
                    (rate) => rate.route === group.route
                  )
                  actions.open({
                    title: 'User group price',
                    description: group.display_name,
                    fields: [
                      boolField('inherit', 'Use group default price', !current),
                      numberField(
                        'rate',
                        'User rate multiplier',
                        current?.rate_multiplier ?? group.rate_multiplier,
                        0.0001
                      ),
                    ],
                    build: (values) => ({
                      method: 'put',
                      path: `/subsite-admin/users/${user.id}/rates`,
                      body: {
                        route: group.route,
                        rate:
                          values.inherit === 'true'
                            ? null
                            : Number(values.rate),
                      },
                      authorization: proof(site, 'user_rate', user.id),
                    }),
                  })
                }}
              >
                {t('Edit')}
              </Button>
            ),
          },
        ]}
      />
    </ResourceState>
  )
}

function UserBonus({
  site,
  user,
  actions,
}: SectionProps & { user: SubsiteUser }) {
  const { t } = useTranslation()
  const [page, setPage] = useState(1)
  const query = useSubsiteResource<{
    wallet: { balance: number; total_redeemed: number; total_consumed: number }
    items: {
      id: number
      action: string
      delta: number
      balance_after: number
      created_at: string
    }[]
  }>(`/subsite-admin/users/${user.id}/bonus?p=${page}&page_size=25`)
  return (
    <ResourceState query={query}>
      <div className='space-y-4'>
        <p className='text-muted-foreground'>
          {t(
            'Bonus credit is isolated, non-cash and usable only by bonus-funded self-operated channels.'
          )}
        </p>
        <p>
          {t('Available bonus')}:{' '}
          <strong>{formatQuota(query.data?.wallet.balance ?? 0)}</strong>
        </p>
        <Button
          variant='outline'
          disabled={
            actions.busy ||
            site.status !== 'active' ||
            !query.data?.wallet.balance
          }
          onClick={() =>
            actions.open({
              title: 'Claw back unused bonus',
              fields: [
                numberField(
                  'quota',
                  'Quota units',
                  1,
                  1,
                  query.data?.wallet.balance ?? 0
                ),
                {
                  name: 'reference',
                  label: 'Transfer reference',
                  value: crypto.randomUUID(),
                  required: true,
                },
              ],
              build: (values) => ({
                method: 'post',
                path: `/subsite-admin/users/${user.id}/bonus-clawback`,
                body: {
                  quota: Number(values.quota),
                  reference: values.reference,
                },
                authorization: proof(site, 'bonus_clawback', user.id),
              }),
            })
          }
        >
          {t('Claw back unused bonus')}
        </Button>
        <StaticDataTable
          data={query.data?.items ?? []}
          getRowKey={(row) => row.id}
          emptyContent={t('No Data')}
          columns={[
            {
              id: 'date',
              header: t('Created at'),
              cell: (row) => new Date(row.created_at).toLocaleString(),
            },
            { id: 'action', header: t('Action'), cell: (row) => t(row.action) },
            {
              id: 'delta',
              header: t('Amount'),
              cell: (row) => formatQuota(row.delta),
            },
            {
              id: 'balance',
              header: t('Remaining bonus'),
              cell: (row) => formatQuota(row.balance_after),
            },
          ]}
        />
        <div className='flex justify-end gap-2'>
          <Button
            size='sm'
            variant='outline'
            disabled={page === 1}
            onClick={() => setPage((value) => value - 1)}
          >
            {t('Previous')}
          </Button>
          <span>{page}</span>
          <Button
            size='sm'
            variant='outline'
            disabled={(query.data?.items.length ?? 0) < 25}
            onClick={() => setPage((value) => value + 1)}
          >
            {t('Next')}
          </Button>
        </div>
      </div>
    </ResourceState>
  )
}

function WalletSection({ site, actions }: SectionProps) {
  const { t } = useTranslation()
  const query = useSubsiteResource<SubsiteWallet>('/subsite-admin/wallet')
  const disabled = actions.busy || site.status !== 'active'
  const transfer = (commission: boolean) =>
    actions.open({
      title: commission
        ? 'Transfer commission to balance'
        : 'Transfer balance to a user',
      description:
        'The server records a single atomic transfer. Keep the reference to safely retry after an interrupted response.',
      fields: [
        ...(commission
          ? []
          : [numberField('user_id', 'User ID', 0, 1, Number.MAX_SAFE_INTEGER)]),
        numberField('quota', 'Quota units', 1, 1, Number.MAX_SAFE_INTEGER),
        {
          name: 'reference',
          label: 'Transfer reference',
          value: crypto.randomUUID(),
          required: true,
        },
      ],
      build: (values) => ({
        method: 'post',
        path: commission
          ? '/subsite-admin/commission/transfer-to-balance'
          : '/subsite-admin/balance-transfers',
        body: {
          quota: Number(values.quota),
          reference: values.reference,
          ...(commission ? {} : { user_id: Number(values.user_id) }),
        },
        authorization: proof(
          site,
          commission ? 'commission' : 'transfer',
          commission ? 0 : Number(values.user_id)
        ),
      }),
    })
  return (
    <ResourceState query={query}>
      <div className='space-y-5'>
        <div className='grid gap-3 sm:grid-cols-3'>
          {[
            ['Frozen commission', query.data?.frozen_commission],
            ['Available commission', query.data?.available_commission],
            ['Commission debt', query.data?.debt_balance],
          ].map(([label, value]) => (
            <div key={label} className='rounded-lg border p-4'>
              <p className='text-muted-foreground'>{t(String(label))}</p>
              <p className='mt-1 text-xl font-semibold'>
                {formatQuota(Number(value ?? 0))}
              </p>
            </div>
          ))}
        </div>
        <div className='flex flex-wrap gap-2'>
          <Button disabled={disabled} onClick={() => transfer(false)}>
            {t('Transfer balance to a user')}
          </Button>
          <Button
            variant='outline'
            disabled={
              disabled ||
              !query.data?.available_commission ||
              Boolean(query.data?.debt_balance)
            }
            onClick={() => transfer(true)}
          >
            {t('Transfer commission to balance')}
          </Button>
        </div>
        <h4 className='font-semibold'>{t('Commission ledger')}</h4>
        <SubsiteList<SubsiteCommission>
          path='/subsite-admin/commission-ledger'
          columns={[
            { id: 'ref', header: t('Reference'), cell: (row) => row.reference },
            { id: 'user', header: t('User ID'), cell: (row) => row.user_id },
            {
              id: 'billed',
              header: t('Billed amount'),
              cell: (row) => formatQuota(row.billed_quota),
            },
            {
              id: 'cost',
              header: t('Platform cost'),
              cell: (row) => formatQuota(row.platform_cost),
            },
            {
              id: 'commission',
              header: t('Commission'),
              cell: (row) => formatQuota(row.spread_quota - row.reversed_quota),
            },
            { id: 'status', header: t('Status'), cell: (row) => t(row.status) },
          ]}
        />
        <h4 className='font-semibold'>{t('Balance transfers')}</h4>
        <SubsiteList<SubsiteTransfer>
          path='/subsite-admin/balance-transfers'
          columns={[
            { id: 'ref', header: t('Reference'), cell: (row) => row.reference },
            { id: 'kind', header: t('Type'), cell: (row) => t(row.kind) },
            { id: 'user', header: t('User ID'), cell: (row) => row.user_id },
            {
              id: 'quota',
              header: t('Amount'),
              cell: (row) => formatQuota(row.quota),
            },
            {
              id: 'date',
              header: t('Created at'),
              cell: (row) => new Date(row.created_at).toLocaleString(),
            },
          ]}
        />
      </div>
    </ResourceState>
  )
}

function RedeemSection({ site, actions }: SectionProps) {
  const { t } = useTranslation()
  const disabled = actions.busy || site.status !== 'active'
  return (
    <div className='space-y-4'>
      <div className='flex flex-wrap items-center justify-between gap-3'>
        <p className='text-muted-foreground'>
          {t(
            'Balance codes reserve the owner balance at issue time. Only unused codes can be revoked and refunded.'
          )}
        </p>
        <Button
          disabled={disabled}
          onClick={() =>
            actions.open({
              title: 'Issue redemption codes',
              fields: [
                {
                  name: 'kind',
                  label: 'Credit type',
                  value: 'balance',
                  options: [
                    { value: 'balance', label: 'Cash balance code' },
                    { value: 'bonus', label: 'Non-cash bonus code' },
                  ],
                },
                numberField(
                  'quota',
                  'Quota per code',
                  1,
                  1,
                  Number.MAX_SAFE_INTEGER
                ),
                numberField('count', 'Number of codes', 1, 1, 100),
                {
                  name: 'expires_at',
                  label: 'Expires at (UTC ISO 8601)',
                  value: new Date(Date.now() + 30 * 86400000).toISOString(),
                  required: true,
                },
                {
                  name: 'reference',
                  label: 'Issue reference',
                  value: crypto.randomUUID(),
                  required: true,
                },
              ],
              build: (values) => ({
                method: 'post',
                path: '/subsite-admin/redeem-codes',
                body: {
                  kind: values.kind,
                  quota: Number(values.quota),
                  count: Number(values.count),
                  expires_at: values.expires_at,
                  reference: values.reference,
                },
                authorization: proof(site, 'redeem_issue'),
              }),
            })
          }
        >
          {t('Issue redemption codes')}
        </Button>
      </div>
      <SubsiteList<SubsiteRedeem>
        path='/subsite-admin/redeem-codes'
        columns={[
          { id: 'hint', header: t('Code hint'), cell: (row) => `…${row.hint}` },
          {
            id: 'kind',
            header: t('Credit type'),
            cell: (row) =>
              t(
                row.kind === 'bonus'
                  ? 'Non-cash bonus code'
                  : 'Cash balance code'
              ),
          },
          {
            id: 'quota',
            header: t('Amount'),
            cell: (row) => formatQuota(row.quota),
          },
          { id: 'status', header: t('Status'), cell: (row) => t(row.status) },
          {
            id: 'expiry',
            header: t('Expires at'),
            cell: (row) => new Date(row.expires_at).toLocaleString(),
          },
          {
            id: 'actions',
            header: t('Actions'),
            cell: (row) => (
              <Button
                size='sm'
                variant='outline'
                disabled={disabled || row.status !== 'unused'}
                onClick={() =>
                  actions.confirm({
                    method: 'post',
                    path: `/subsite-admin/redeem-codes/${row.id}/revoke`,
                    body: {},
                    authorization: proof(site, 'redeem_revoke', row.id),
                  })
                }
              >
                {t('Revoke')}
              </Button>
            ),
          },
        ]}
      />
    </div>
  )
}

function AuditSection() {
  const { t } = useTranslation()
  return (
    <SubsiteList<SubsiteAudit>
      path='/subsite-admin/audit-logs'
      columns={[
        {
          id: 'date',
          header: t('Created at'),
          cell: (row) => new Date(row.created_at).toLocaleString(),
        },
        { id: 'actor', header: t('Actor'), cell: (row) => row.actor_user_id },
        { id: 'action', header: t('Action'), cell: (row) => row.action },
        {
          id: 'target',
          header: t('Target'),
          cell: (row) => `${row.target_type} #${row.target_id}`,
        },
        { id: 'detail', header: t('Detail'), cell: (row) => row.detail },
      ]}
    />
  )
}
