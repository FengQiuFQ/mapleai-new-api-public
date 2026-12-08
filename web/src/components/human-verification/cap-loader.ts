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
declare global {
  interface Window {
    CAP_DISABLE_WIDGET_REF?: boolean
  }
}

/** The solver is served by this site (copied from the pinned `@cap.js/wasm`). */
export const CAP_WASM_URL = '/cap/cap_wasm_bg.wasm'

let capWidgetPromise: Promise<void> | null = null

/**
 * Load the `<cap-widget>` custom element once.
 *
 * The widget starts fetching its WebAssembly solver while its module
 * evaluates, from a third-party CDN unless `CAP_CUSTOM_WASM_URL` is already
 * set, so every global is set before the dynamic import. The HashWX and pako
 * URLs are never requested (the server only issues SHA-256 challenges and no
 * instrumentation); they point at this site so no code path can reach a third
 * party. `CAP_DISABLE_WIDGET_REF` keeps the page URL out of the credit link.
 */
export function loadCapWidget(): Promise<void> {
  if (capWidgetPromise) return capWidgetPromise
  window.CAP_CUSTOM_WASM_URL = CAP_WASM_URL
  window.CAP_CUSTOM_HASHWX_URL = '/cap/hashwx.wasm'
  window.CAP_PAKO_URL = '/cap/pako_inflate.min.js'
  window.CAP_DISABLE_WIDGET_REF = true
  window.CAP_SILENT = import.meta.env.PROD
  capWidgetPromise = import('@cap.js/widget').then(
    () => undefined,
    (error: unknown) => {
      capWidgetPromise = null
      throw error
    }
  )
  return capWidgetPromise
}
