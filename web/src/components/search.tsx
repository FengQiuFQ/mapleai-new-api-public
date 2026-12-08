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
import { SearchIcon } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { useSearch } from '@/context/search-provider'
import { cn } from '@/lib/utils'

import { Button } from './ui/button'

type SearchProps = {
  className?: string
  type?: React.HTMLInputTypeAttribute
  placeholder?: string
}

// The shortcut hint names the modifier this keyboard has; the shortcut
// itself accepts either key.
const SHORTCUT_MODIFIER =
  typeof navigator !== 'undefined' &&
  /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent)
    ? '⌘'
    : 'Ctrl'

export function Search({ className = '', placeholder }: SearchProps) {
  const { t } = useTranslation()
  const { setOpen } = useSearch()
  const resolvedPlaceholder = placeholder ?? t('Search')
  return (
    <Button
      variant='outline'
      className={cn(
        'group text-muted-foreground hover:bg-accent relative h-9 w-full flex-1 justify-start rounded-lg bg-transparent ps-9 text-sm font-normal shadow-none sm:w-40 sm:pe-20 md:flex-none lg:w-52 xl:w-64',
        className
      )}
      onClick={() => setOpen(true)}
      aria-label={resolvedPlaceholder}
    >
      <SearchIcon
        aria-hidden='true'
        className='absolute start-3 top-1/2 -translate-y-1/2'
        size={16}
      />
      <span className='truncate'>{resolvedPlaceholder}</span>
      <span
        aria-hidden='true'
        className='pointer-events-none absolute end-2 top-1/2 hidden -translate-y-1/2 items-center gap-1 select-none sm:flex'
      >
        <kbd className='bg-muted/60 flex h-5 min-w-5 items-center justify-center rounded border px-1 font-sans text-[10px] font-medium'>
          {SHORTCUT_MODIFIER}
        </kbd>
        <kbd className='bg-muted/60 flex h-5 min-w-5 items-center justify-center rounded border px-1 font-sans text-[10px] font-medium'>
          K
        </kbd>
      </span>
    </Button>
  )
}
