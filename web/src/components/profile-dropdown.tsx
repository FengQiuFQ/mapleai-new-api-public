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
import { useNavigate } from '@tanstack/react-router'
import {
  Check,
  ChevronsUpDown,
  KeyRound,
  Languages,
  LogOut,
  SunMoon,
  User,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { SignOutDialog } from '@/components/sign-out-dialog'
import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { SidebarMenuButton } from '@/components/ui/sidebar'
import { useTheme } from '@/context/theme-provider'
import { useChangeLanguage } from '@/hooks/use-change-language'
import useDialogState from '@/hooks/use-dialog'
import { useIsSidebarModuleVisible } from '@/hooks/use-sidebar-config'
import { useUserDisplay } from '@/hooks/use-user-display'
import { INTERFACE_LANGUAGE_OPTIONS } from '@/i18n/languages'
import { getUserAvatarFallback } from '@/lib/avatar'
import { useAuthStore } from '@/stores/auth-store'

const avatarFallbackClassName = 'bg-primary/10 text-primary font-semibold'

const THEME_OPTIONS = [
  { value: 'light', labelKey: 'Light' },
  { value: 'dark', labelKey: 'Dark' },
  { value: 'system', labelKey: 'System' },
] as const

type ProfileDropdownProps = {
  /** `sidebar` shows the avatar with the name as a full-width sidebar row. */
  variant?: 'avatar' | 'sidebar'
}

export function ProfileDropdown(props: ProfileDropdownProps) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const [open, setOpen] = useDialogState()
  const user = useAuthStore((state) => state.auth.user)
  const { displayName, roleLabel, secondaryText } = useUserDisplay(user)
  const isKeysVisible = useIsSidebarModuleVisible('/keys')
  const { theme, setTheme } = useTheme()
  const avatarName = user?.username || displayName
  const avatarFallback = getUserAvatarFallback(avatarName)
  const { currentLanguage, changeLanguage } = useChangeLanguage()
  const inSidebar = props.variant === 'sidebar'
  // The English word stays beside the translation, so someone who cannot
  // read the current language can still find the way back.
  const translatedLanguage = t('Language')
  const languageLabel =
    translatedLanguage === 'Language'
      ? translatedLanguage
      : `${translatedLanguage} / Language`

  return (
    <>
      <DropdownMenu modal={false}>
        {inSidebar ? (
          <DropdownMenuTrigger
            render={
              <SidebarMenuButton
                size='lg'
                tooltip={displayName}
                aria-label={t('Account menu')}
                className='h-11'
              />
            }
          >
            <Avatar className='border-sidebar-border size-8 border'>
              <AvatarFallback className='bg-muted text-foreground text-xs font-semibold'>
                {avatarFallback}
              </AvatarFallback>
            </Avatar>
            <span className='min-w-0 flex-1 truncate text-start text-sm font-medium'>
              {displayName}
            </span>
            <ChevronsUpDown
              className='text-muted-foreground ms-auto size-4'
              aria-hidden='true'
            />
          </DropdownMenuTrigger>
        ) : (
          <DropdownMenuTrigger
            render={<Button variant='ghost' className='relative size-6 p-0' />}
          >
            <Avatar className='size-6'>
              <AvatarFallback
                className={`${avatarFallbackClassName} text-[11px]`}
              >
                {avatarFallback}
              </AvatarFallback>
            </Avatar>
          </DropdownMenuTrigger>
        )}
        <DropdownMenuContent
          side={inSidebar ? 'top' : 'bottom'}
          align={inSidebar ? 'start' : 'end'}
          sideOffset={8}
          className={inSidebar ? 'w-(--anchor-width) min-w-56' : 'w-56'}
        >
          <div className='grid gap-0.5 px-1.5 py-1.5'>
            <div className='flex min-w-0 items-center gap-1.5'>
              <p className='text-foreground truncate text-sm font-medium'>
                {displayName}
              </p>
              {roleLabel && (
                <Badge variant='outline' className='shrink-0 px-1.5 py-0'>
                  {roleLabel}
                </Badge>
              )}
            </div>
            {secondaryText && (
              <p className='text-muted-foreground truncate text-xs'>
                {secondaryText}
              </p>
            )}
          </div>

          <DropdownMenuSeparator />

          <DropdownMenuItem onClick={() => navigate({ to: '/profile' })}>
            <User className='size-4' />
            {t('Profile')}
          </DropdownMenuItem>

          {isKeysVisible && (
            <DropdownMenuItem onClick={() => navigate({ to: '/keys' })}>
              <KeyRound className='size-4' />
              {t('API Keys')}
            </DropdownMenuItem>
          )}

          <DropdownMenuSeparator />

          <DropdownMenuSub>
            <DropdownMenuSubTrigger>
              <SunMoon className='size-4' />
              {t('Theme')}
            </DropdownMenuSubTrigger>
            <DropdownMenuSubContent>
              {THEME_OPTIONS.map((option) => (
                <DropdownMenuItem
                  key={option.value}
                  onClick={() => setTheme(option.value)}
                >
                  {t(option.labelKey)}
                  {theme === option.value && (
                    <Check className='ms-auto size-3.5' aria-hidden='true' />
                  )}
                </DropdownMenuItem>
              ))}
            </DropdownMenuSubContent>
          </DropdownMenuSub>

          <DropdownMenuSub>
            <DropdownMenuSubTrigger>
              <Languages className='size-4' />
              {languageLabel}
            </DropdownMenuSubTrigger>
            <DropdownMenuSubContent>
              {INTERFACE_LANGUAGE_OPTIONS.map((lang) => (
                <DropdownMenuItem
                  key={lang.code}
                  onClick={() => changeLanguage(lang.code)}
                >
                  {lang.label}
                  {currentLanguage === lang.code && (
                    <Check className='ms-auto size-3.5' aria-hidden='true' />
                  )}
                </DropdownMenuItem>
              ))}
            </DropdownMenuSubContent>
          </DropdownMenuSub>

          <DropdownMenuSeparator />

          <DropdownMenuItem variant='destructive' onClick={() => setOpen(true)}>
            <LogOut className='size-4' />
            {t('Sign out')}
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>

      <SignOutDialog open={!!open} onOpenChange={setOpen} />
    </>
  )
}
