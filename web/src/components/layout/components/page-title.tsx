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
import { createContext, useContext, type ReactNode } from 'react'

const PageTitleContext = createContext<HTMLElement | null>(null)

type PageTitleProviderProps = {
  /** Element in the app header that shows the current page title */
  container: HTMLElement | null
  children: ReactNode
}

export function PageTitleProvider(props: PageTitleProviderProps) {
  return (
    <PageTitleContext.Provider value={props.container}>
      {props.children}
    </PageTitleContext.Provider>
  )
}

/**
 * The header slot for the page title, or null when the page is rendered
 * outside the console shell and has to show its title itself.
 */
// eslint-disable-next-line react-refresh/only-export-components
export function usePageTitleContainer(): HTMLElement | null {
  return useContext(PageTitleContext)
}
