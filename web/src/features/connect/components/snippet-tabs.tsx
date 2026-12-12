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

import { CodeBlock } from '@/components/ai-elements/code-block'
import { CopyButton } from '@/components/copy-button'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'

import type { ConnectSnippet } from '../lib/agents'

type SnippetTabsProps = {
  snippets: readonly ConnectSnippet[]
  /**
   * The same snippets rendered with the real API key. When given, the copy
   * button copies these while the masked `snippets` stay on screen.
   */
  copySnippets?: readonly ConnectSnippet[]
  resolveCopy?: (id: string) => Promise<string | null>
  copyDisabled?: boolean
  'aria-label': string
}

/** One code block with a tab per alternative (platform, file, …). */
export function SnippetTabs(props: SnippetTabsProps) {
  const { t } = useTranslation()
  const [activeId, setActiveId] = useState(props.snippets[0]?.id)
  const current =
    props.snippets.find((snippet) => snippet.id === activeId) ??
    props.snippets[0]
  if (!current) return null

  const copyValue =
    props.copySnippets?.find((snippet) => snippet.id === current.id)?.code ??
    current.code
  const { resolveCopy } = props
  const label = current.translateLabel ? t(current.label) : current.label

  return (
    <div className='min-w-0'>
      {props.snippets.length > 1 && (
        <Tabs
          value={current.id}
          onValueChange={(value) => setActiveId(String(value))}
        >
          <TabsList
            variant='line'
            aria-label={props['aria-label']}
            className='max-w-full justify-start overflow-x-auto'
          >
            {props.snippets.map((snippet) => (
              <TabsTrigger
                key={snippet.id}
                value={snippet.id}
                className='flex-none px-2 font-mono text-xs'
              >
                {snippet.translateLabel ? t(snippet.label) : snippet.label}
              </TabsTrigger>
            ))}
          </TabsList>
        </Tabs>
      )}
      <CodeBlock
        code={current.code}
        language={current.language}
        title={label}
        showToolbar
      >
        <CopyButton
          key={current.id}
          value={resolveCopy ? () => resolveCopy(current.id) : copyValue}
          disabled={props.copyDisabled}
          tooltip={t('Copy code')}
          aria-label={t('Copy code')}
        />
      </CodeBlock>
    </div>
  )
}
