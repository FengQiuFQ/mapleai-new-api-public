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
import {
  Archive,
  Globe,
  BookOpen,
  Box,
  Cable,
  CreditCard,
  FileText,
  Gift,
  KeyRound,
  LayoutGrid,
  ListChecks,
  PlugZap,
  Radio,
  ServerCog,
  Settings,
  ShieldCheck,
  Ticket,
  User,
  UserPlus,
  Users,
  Activity,
  ChartPie,
  Wallet,
  Workflow,
  Store,
} from 'lucide-react'
import type { ElementType } from 'react'
import { useTranslation } from 'react-i18next'

import type {
  NavItem,
  SidebarBadges,
  SidebarData,
} from '@/components/layout/types'
import { findConnectAgent } from '@/features/connect/lib/agents'
import { WALLET_SECTION } from '@/features/wallet/constants'
import { useStatus } from '@/hooks/use-status'
import { getLobeIcon } from '@/lib/lobe-icon'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

/** Clients listed under the setup guide; the hub lists every client. */
const SIDEBAR_AGENT_IDS = [
  'claude-code',
  'codex',
  'gemini-cli',
  'opencode',
  'cherry-studio',
  'pi',
] as const

const agentIcons = new Map<string, ElementType>()

/** The agent's brand mark in one colour, sized for a sidebar row. */
function agentSidebarIcon(iconName: string): ElementType {
  const monoName = iconName.replace('.Color', '')
  let icon = agentIcons.get(monoName)
  if (!icon) {
    icon = function AgentIcon() {
      return getLobeIcon(monoName, 16)
    }
    agentIcons.set(monoName, icon)
  }
  return icon
}

/**
 * Root navigation groups for the application sidebar.
 *
 * These are shown when the URL does not match any nested sidebar view
 * registered in `layout/lib/sidebar-view-registry.ts`.
 */
export function useSidebarData(badges: SidebarBadges = {}): SidebarData {
  const { t } = useTranslation()
  const { status } = useStatus()
  const mainSite = useAuthStore(
    (state) => (state.auth.user?.subsite_id ?? 0) === 0
  )
  const docsLink = typeof status?.docs_link === 'string' ? status.docs_link : ''

  // Product names are not translated.
  const agentItems = SIDEBAR_AGENT_IDS.flatMap((agentId) => {
    const agent = findConnectAgent(agentId)
    if (!agent) return []
    return [
      {
        title: agent.name,
        url: `/connect/${agent.id}`,
        icon: agentSidebarIcon(agent.icon),
      },
    ]
  })

  const moreItems: NavItem[] = [
    { title: t('Model Square'), url: '/pricing', icon: LayoutGrid },
  ]
  if (docsLink) {
    moreItems.push({
      title: t('Docs'),
      url: docsLink,
      icon: BookOpen,
      external: true,
    })
  }

  return {
    navGroups: [
      {
        id: 'workspace',
        title: t('Workspace'),
        items: [
          {
            title: t('Dashboard'),
            url: '/dashboard/overview',
            icon: LayoutGrid,
          },
          { title: t('API Keys'), url: '/keys', icon: KeyRound },
          {
            title: t('Service status'),
            url: '/service-status',
            icon: Activity,
          },
          { title: t('Analytics'), url: '/dashboard/models', icon: ChartPie },
        ],
      },
      {
        id: 'billing',
        title: t('Top up & billing'),
        items: [
          {
            title: t('Online top-up'),
            url: '/wallet',
            search: { section: WALLET_SECTION.TOPUP },
            icon: Wallet,
          },
          {
            title: t('Redeem a code'),
            url: '/wallet',
            search: { section: WALLET_SECTION.REDEEM },
            icon: Gift,
          },
          {
            title: t('Billing history'),
            url: '/wallet',
            search: { section: WALLET_SECTION.BILLING },
            icon: FileText,
          },
        ],
      },
      {
        id: 'ai-tools',
        title: t('AI tools'),
        items: [
          {
            title: t('Task Logs'),
            url: '/usage-logs/task',
            activeUrls: ['/usage-logs/drawing'],
            configUrls: ['/usage-logs/drawing', '/usage-logs/task'],
            icon: ListChecks,
          },
          {
            title: t('Setup guide'),
            icon: Cable,
            activeUrls: ['/connect'],
            items: [
              { title: t('All clients'), url: '/connect', icon: Store },
              ...agentItems,
            ],
          },
        ],
      },
      {
        id: 'account',
        title: t('Account & support'),
        items: [
          { title: t('Teams'), url: '/teams', icon: Users },
          { title: t('Referral rewards'), url: '/referral', icon: UserPlus },
          ...(mainSite
            ? [{ title: t('Subsites'), url: '/subsites', icon: Globe }]
            : []),
          { title: t('Profile'), url: '/profile', icon: User },
          {
            title: t('Security records'),
            url: '/usage-logs/audit',
            icon: ShieldCheck,
          },
        ],
      },
      {
        id: 'admin',
        title: t('Admin'),
        items: [
          {
            title: t('Channels'),
            url: '/channels',
            icon: Radio,
          },
          {
            title: t('Models'),
            url: '/models/metadata',
            icon: Box,
          },
          {
            title: t('Users'),
            url: '/users',
            icon: Users,
          },
          {
            title: t('Redemption Codes'),
            url: '/redemption-codes',
            icon: Ticket,
          },
          {
            title: t('Subscriptions'),
            url: '/subscriptions',
            icon: CreditCard,
          },
          ...(mainSite
            ? [
                {
                  title: t('Subsite management'),
                  url: '/admin-subsites',
                  icon: Globe,
                },
                {
                  title: t('Operations center'),
                  url: '/ops-center',
                  icon: Activity,
                  requiredRole: ROLE.SUPER_ADMIN,
                },
                {
                  title: t('Backups'),
                  url: '/backups',
                  icon: Archive,
                  requiredRole: ROLE.SUPER_ADMIN,
                },
                {
                  title: t('Application releases'),
                  url: '/app-release',
                  icon: Box,
                  requiredRole: ROLE.SUPER_ADMIN,
                },
              ]
            : []),
          {
            title: t('System Info'),
            url: '/system-info',
            icon: ServerCog,
            requiredRole: ROLE.SUPER_ADMIN,
          },
          {
            title: t('Plugins'),
            url: '/task-plugins',
            icon: PlugZap,
            requiredRole: ROLE.SUPER_ADMIN,
          },
          {
            title: t('Request processing'),
            url: '/request-processing',
            icon: Workflow,
            requiredRole: ROLE.SUPER_ADMIN,
          },
          {
            title: t('System Settings'),
            url: '/system-settings/site',
            activeUrls: ['/system-settings'],
            icon: Settings,
            requiredRole: ROLE.SUPER_ADMIN,
            // Model pricing lives in System Settings.
            badge: badges.modelPricing,
          },
        ],
      },
      {
        // Shown without a heading, closing the list.
        id: 'more',
        title: '',
        items: moreItems,
      },
    ],
  }
}
