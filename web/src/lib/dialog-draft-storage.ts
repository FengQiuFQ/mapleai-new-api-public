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
export const DIALOG_DRAFT_PREFIX = 'maple:dialog-draft:v1:'

export function dialogDraftStorage(): Storage | undefined {
  try {
    return window.sessionStorage
  } catch {
    return undefined
  }
}

/** Signing out removes only this user's drafts from the current tab. */
export function clearUserDialogDrafts(
  userId: string | number | undefined
): void {
  if (userId === undefined) return
  try {
    const target = dialogDraftStorage()
    if (!target) return
    const prefix = `${DIALOG_DRAFT_PREFIX}${userId}:`
    const keys = Array.from({ length: target.length }, (_, index) =>
      target.key(index)
    )
    for (const key of keys) if (key?.startsWith(prefix)) target.removeItem(key)
  } catch {
    // Disabled storage has no usable draft to restore.
  }
}
