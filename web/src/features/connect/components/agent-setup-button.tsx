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
import { Check } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { useCopyToClipboard } from '@/hooks/use-copy-to-clipboard'
import { useSystemConfig } from '@/hooks/use-system-config'
import { getLobeIcon } from '@/lib/lobe-icon'

/** Copies public onboarding instructions; never reads a user's API key. */
export function AgentSetupButton() {
  const { t } = useTranslation()
  const { systemName } = useSystemConfig()
  const { copiedText, copyToClipboard } = useCopyToClipboard({
    successMessage: t('Agent prompt copied'),
  })
  const prompt = t(
    'Read {{url}} and follow its setup instructions to connect my Agent to {{siteName}}.',
    {
      url: `${window.location.origin}/agent-setup/prompt.md`,
      siteName: systemName.replaceAll(/[\r\n`]/g, ' ').trim(),
      interpolation: { escapeValue: false },
    }
  )
  const copied = copiedText === prompt

  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <Button
            type='button'
            variant='outline'
            className='maple-press bg-muted/40 max-w-full min-w-0 rounded-full px-3'
            onClick={() => void copyToClipboard(prompt)}
          />
        }
      >
        {copied && <Check aria-hidden='true' />}
        <span className='min-w-0 truncate' aria-live='polite'>
          {copied ? t('Agent prompt copied') : t('Let Agent connect')}
        </span>
        <span className='flex shrink-0 items-center gap-1' aria-hidden='true'>
          {['Claude', 'OpenAI', 'Cursor', 'OpenCode'].map((icon) => (
            <span key={icon}>{getLobeIcon(icon, 16)}</span>
          ))}
        </span>
      </TooltipTrigger>
      <TooltipContent>
        {t(
          'Copy setup instructions for Claude Code, Codex, Cursor, and OpenCode'
        )}
      </TooltipContent>
    </Tooltip>
  )
}
