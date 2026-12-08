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
  Children,
  isValidElement,
  useState,
  type ReactElement,
  type ReactNode,
} from 'react'
import { createPortal } from 'react-dom'

import { useMediaQuery } from '@/hooks/use-media-query'
import { cn } from '@/lib/utils'

import { Main } from './main'
import { PageFooterProvider } from './page-footer'
import { usePageTitleContainer } from './page-title'

type SlotProps = { children?: ReactNode }

function SectionPageLayoutTitle(_props: SlotProps) {
  return null
}
SectionPageLayoutTitle.displayName = 'SectionPageLayout.Title'

function SectionPageLayoutActions(_props: SlotProps) {
  return null
}
SectionPageLayoutActions.displayName = 'SectionPageLayout.Actions'

function SectionPageLayoutContent(_props: SlotProps) {
  return null
}
SectionPageLayoutContent.displayName = 'SectionPageLayout.Content'

function SectionPageLayoutBreadcrumb(_props: SlotProps) {
  return null
}
SectionPageLayoutBreadcrumb.displayName = 'SectionPageLayout.Breadcrumb'

function SectionPageLayoutToolbar(_props: SlotProps) {
  return null
}
SectionPageLayoutToolbar.displayName = 'SectionPageLayout.Toolbar'

export type SectionPageLayoutProps = {
  children: ReactNode
  fixedContent?: boolean
  stackActionsOnMobile?: boolean
}

export function SectionPageLayout(props: SectionPageLayoutProps) {
  const [footerContainer, setFooterContainer] = useState<HTMLDivElement | null>(
    null
  )

  const titleContainer = usePageTitleContainer()

  let title: ReactNode = null
  let actions: ReactNode = null
  let content: ReactNode = null
  let breadcrumb: ReactNode = null
  let toolbar: ReactNode = null

  Children.forEach(props.children, (node) => {
    if (!isValidElement(node)) return
    const child = node as ReactElement<SlotProps>
    if (child.type === SectionPageLayoutTitle) title = child.props.children
    else if (child.type === SectionPageLayoutActions) {
      actions = child.props.children
    } else if (child.type === SectionPageLayoutContent) {
      content = child.props.children
    } else if (child.type === SectionPageLayoutBreadcrumb) {
      breadcrumb = child.props.children
    } else if (child.type === SectionPageLayoutToolbar) {
      toolbar = child.props.children
    }
  })

  // On desktop the page's actions sit next to its title in the top bar; a
  // narrow screen keeps them in the page, where they can wrap.
  const hasRoomForHeaderActions = useMediaQuery('(min-width: 1280px)')
  const actionsInHeader = titleContainer != null && hasRoomForHeaderActions
  const actionsInPage = actions != null && !actionsInHeader
  const showTopRow = !titleContainer || actionsInPage || breadcrumb != null

  return (
    <PageFooterProvider container={footerContainer}>
      <Main>
        {/* Inside the console shell the title lives in the top bar. */}
        {titleContainer &&
          createPortal(
            <div className='flex min-w-0 flex-1 items-center gap-3'>
              <h2 className='flex min-w-0 items-center gap-2 truncate text-[15px] font-semibold tracking-tight sm:text-base'>
                {title}
              </h2>
              {actionsInHeader && actions != null && (
                <div className='ms-auto flex min-w-0 shrink-0 items-center gap-2'>
                  {actions}
                </div>
              )}
            </div>,
            titleContainer
          )}
        {/* Page-wide controls (time range, refresh) sit in a strip under the
            top bar and stay put while the content scrolls. */}
        {toolbar != null && (
          <div
            data-slot='page-toolbar'
            className='flex min-h-12 shrink-0 flex-wrap items-center gap-2 border-b px-3 py-1.5 sm:px-5'
          >
            {toolbar}
          </div>
        )}
        {showTopRow && (
          <div className='shrink-0 px-4 pt-4 pb-2.5 sm:px-6 sm:pt-5 sm:pb-3 2xl:px-12'>
            {breadcrumb != null && (
              <div className='mb-2 sm:mb-3'>{breadcrumb}</div>
            )}
            <div className='flex flex-wrap items-center justify-between gap-x-3 gap-y-2 sm:gap-x-4'>
              {!titleContainer && (
                <div
                  className={
                    props.stackActionsOnMobile
                      ? 'min-w-0 flex-1 max-sm:basis-full'
                      : 'min-w-0 flex-1'
                  }
                >
                  <h2 className='truncate text-base font-bold tracking-tight sm:text-lg'>
                    {title}
                  </h2>
                </div>
              )}
              {actionsInPage && (
                <div className='ms-auto flex max-w-full shrink-0 flex-wrap items-center justify-end gap-2 sm:gap-x-4'>
                  {actions}
                </div>
              )}
            </div>
          </div>
        )}

        <div
          data-slot='page-content'
          data-scroll-restoration-id='console-page-content'
          className={cn(
            'min-h-0 flex-1 px-4 pb-[max(1rem,env(safe-area-inset-bottom))] sm:px-6 sm:pb-[max(1.5rem,env(safe-area-inset-bottom))] 2xl:px-12',
            props.fixedContent ? 'overflow-hidden' : 'overflow-auto',
            showTopRow ? 'pt-1 sm:pt-1.5' : 'pt-4 sm:pt-6'
          )}
        >
          {content}
        </div>

        <div
          ref={setFooterContainer}
          className='bg-background shrink-0 border-t px-4 py-2.5 pb-[max(0.625rem,env(safe-area-inset-bottom))] empty:hidden sm:px-6 sm:py-3 sm:pb-[max(0.75rem,env(safe-area-inset-bottom))] 2xl:px-12'
        />
      </Main>
    </PageFooterProvider>
  )
}

SectionPageLayout.Title = SectionPageLayoutTitle
SectionPageLayout.Actions = SectionPageLayoutActions
SectionPageLayout.Content = SectionPageLayoutContent
SectionPageLayout.Breadcrumb = SectionPageLayoutBreadcrumb
SectionPageLayout.Toolbar = SectionPageLayoutToolbar
