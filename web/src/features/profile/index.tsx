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
  Bell,
  CalendarDays,
  KeyRound,
  Link2,
  PanelLeft,
  ShieldCheck,
  UserRound,
  type LucideIcon,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { TitledCard } from '@/components/ui/titled-card'
import { AccessTokensCard } from '@/features/security/components/access-tokens-card'
import { AccountActionCard } from '@/features/security/components/account-action-card'
import { AccountBindings } from '@/features/security/components/account-bindings'
import { LoginSessionsCard } from '@/features/security/components/login-sessions-card'
import { PasskeyCard } from '@/features/security/components/passkey-card'
import { PrivacyCard } from '@/features/security/components/privacy-card'
import { TwoFACard } from '@/features/security/components/two-fa-card'
import { useStatus } from '@/hooks/use-status'
import { useAuthStore } from '@/stores/auth-store'

import { BasicInfoCard } from './components/basic-info-card'
import { CheckinCalendarCard } from './components/checkin-calendar-card'
import { ProfileDetailsCard } from './components/profile-details-card'
import { ProfileSettingsCard } from './components/profile-settings-card'
import { SidebarModulesCard } from './components/sidebar-modules-card'
import { useProfile, useProfileTab } from './hooks'

type ProfileTabId =
  | 'basic'
  | 'login'
  | 'security'
  | 'notifications'
  | 'sidebar'
  | 'check-in'

type ProfileTab = {
  id: ProfileTabId
  /** Already translated */
  label: string
  icon: LucideIcon
}

export function Profile() {
  const { t } = useTranslation()
  const { profile, loading, refreshProfile } = useProfile()
  const { status } = useStatus()
  const permissions = useAuthStore((s) => s.auth.user?.permissions)

  const checkinEnabled = status?.checkin_enabled === true
  const canConfigureSidebar = permissions?.sidebar_settings !== false
  // Older cached status payloads lack these fields; the site default is on.
  const quotaRemindEnabled = status?.quota_remind_enabled !== false
  const quotaRemindThreshold = status?.quota_remind_threshold ?? 0

  // Only tabs with something in them are listed.
  const tabs: ProfileTab[] = [
    { id: 'basic', label: t('Basic Info'), icon: UserRound },
    { id: 'login', label: t('Sign-in methods'), icon: KeyRound },
    { id: 'security', label: t('Account security'), icon: ShieldCheck },
    { id: 'notifications', label: t('Notifications'), icon: Bell },
  ]
  if (canConfigureSidebar) {
    tabs.push({ id: 'sidebar', label: t('Sidebar'), icon: PanelLeft })
  }
  if (checkinEnabled) {
    tabs.push({
      id: 'check-in',
      label: t('Daily Check-in'),
      icon: CalendarDays,
    })
  }
  const [activeTab, selectTab] = useProfileTab(
    tabs.map((tab) => tab.id),
    'basic'
  )

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t('Profile')}</SectionPageLayout.Title>
      <SectionPageLayout.Content>
        <Tabs
          value={activeTab}
          onValueChange={(value) => selectTab(value as ProfileTabId)}
          className='mx-auto w-full max-w-4xl gap-5'
        >
          <div className='overflow-x-auto border-b'>
            <TabsList
              variant='line'
              aria-label={t('Profile')}
              className='justify-start gap-5 group-data-horizontal/tabs:h-10'
            >
              {tabs.map((tab) => (
                <TabsTrigger key={tab.id} value={tab.id} className='flex-none'>
                  <tab.icon aria-hidden='true' />
                  {tab.label}
                </TabsTrigger>
              ))}
            </TabsList>
          </div>

          <TabsContent value='basic' className='space-y-4'>
            <BasicInfoCard profile={profile} loading={loading} />
            {profile && (
              <ProfileDetailsCard
                profile={profile}
                onProfileUpdate={refreshProfile}
              />
            )}
            <AccessTokensCard />
          </TabsContent>
          <TabsContent value='login' className='space-y-4'>
            {profile && (
              <>
                <AccountActionCard
                  action='password'
                  username={profile.username}
                  hasPassword={profile.has_password}
                  onUpdate={refreshProfile}
                />
                <TitledCard
                  title={t('Account Bindings')}
                  icon={<Link2 className='size-4' />}
                  headerClassName='px-3 py-2.5 !pb-2.5 sm:px-4 sm:py-2.5 sm:!pb-2.5'
                  contentClassName='p-3 sm:p-3'
                  titleClassName='text-sm sm:text-sm'
                  iconClassName='size-7 sm:size-7'
                  disableHoverEffect
                >
                  <AccountBindings
                    profile={profile}
                    onUpdate={refreshProfile}
                  />
                </TitledCard>
              </>
            )}
            <PasskeyCard loading={loading} />
          </TabsContent>
          <TabsContent value='security' className='space-y-4'>
            <TwoFACard loading={loading} />
            <LoginSessionsCard />
            {profile && (
              <>
                <PrivacyCard profile={profile} onUpdate={refreshProfile} />
                <AccountActionCard
                  action='delete'
                  username={profile.username}
                />
              </>
            )}
          </TabsContent>
          <TabsContent value='notifications'>
            <ProfileSettingsCard
              profile={profile}
              loading={loading}
              onProfileUpdate={refreshProfile}
              quotaRemindEnabled={quotaRemindEnabled}
              quotaRemindThreshold={quotaRemindThreshold}
            />
          </TabsContent>
          {canConfigureSidebar && (
            <TabsContent value='sidebar'>
              <SidebarModulesCard />
            </TabsContent>
          )}
          {checkinEnabled && (
            <TabsContent value='check-in'>
              <CheckinCalendarCard checkinEnabled={checkinEnabled} />
            </TabsContent>
          )}
        </Tabs>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
