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
let activeTransition: ViewTransition | undefined
let revision = 0

/** Invalidate a queued update before skipping its animation. */
export function cancelThemeTransition(): void {
  revision++
  activeTransition?.skipTransition()
  activeTransition = undefined
}

/** Cross-fade one complete theme frame; a newer click always takes priority. */
export function transitionTheme(update: () => void): void {
  cancelThemeTransition()
  const currentRevision = revision
  if (
    !document.startViewTransition ||
    window.matchMedia('(prefers-reduced-motion: reduce)').matches
  ) {
    update()
    return
  }

  const transition = document.startViewTransition(() => {
    if (revision === currentRevision) update()
  })
  activeTransition = transition
  // Resizing or hiding a tab can skip snapshots while the theme still applies.
  void transition.ready.catch(() => undefined)
  void transition.finished
    .catch(() => undefined)
    .then(() => {
      if (activeTransition === transition) activeTransition = undefined
    })
}
