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
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'

import { AppHumanCheckPage } from '@/features/auth/human-check/page'

import './i18n/config'

import './styles/index.css'

document.documentElement.classList.add(
  matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'
)
// The isolated Cap widget uses the public challenge endpoints anonymously.
window.CAP_CUSTOM_FETCH = (input, init) =>
  fetch(input, { ...init, credentials: 'omit', referrerPolicy: 'no-referrer' })
const root = document.querySelector<HTMLElement>('#root')
if (root) {
  createRoot(root).render(
    <StrictMode>
      <AppHumanCheckPage />
    </StrictMode>
  )
}
