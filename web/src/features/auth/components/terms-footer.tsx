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
import { Fragment } from 'react'
import { useTranslation } from 'react-i18next'

import { cn } from '@/lib/utils'
import { useSystemConfigStore } from '@/stores/system-config-store'

import type { SystemStatus } from '../types'

interface TermsFooterProps {
  className?: string
  status?: SystemStatus | null
}

/**
 * Small print under the auth card: links to the legal documents the site has
 * enabled, then the copyright line.
 */
export function TermsFooter(props: TermsFooterProps) {
  const { t } = useTranslation()
  const systemName = useSystemConfigStore((state) => state.config.systemName)
  const currentYear = new Date().getFullYear()

  const links: Array<{ label: string; href: string }> = []
  if (props.status?.user_agreement_enabled) {
    links.push({ label: t('User Agreement'), href: '/user-agreement' })
  }
  if (props.status?.privacy_policy_enabled) {
    links.push({ label: t('Privacy Policy'), href: '/privacy-policy' })
  }

  return (
    <footer
      className={cn(
        'text-muted-foreground flex flex-col items-center gap-2 text-center text-xs',
        props.className
      )}
    >
      {links.length > 0 && (
        <nav
          aria-label={t('Legal')}
          className='flex flex-wrap items-center justify-center gap-x-2 gap-y-1'
        >
          {links.map((link, index) => (
            <Fragment key={link.href}>
              {index > 0 && <span aria-hidden='true'>·</span>}
              <a
                href={link.href}
                className='hover:text-foreground underline-offset-4 transition-colors hover:underline'
              >
                {link.label}
              </a>
            </Fragment>
          ))}
        </nav>
      )}
      <p>
        &copy; {currentYear} {systemName}. {t('footer.defaultCopyright')}
      </p>
    </footer>
  )
}
