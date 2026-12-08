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
import { formatUseTime } from '@/lib/format'

/** Use the recorded post-first-token interval, independently of whole-request TPS. */
export function getPostFirstTokenRate(
  outputTokens: number,
  firstTokenMs: number | null | undefined,
  durationSeconds: number
): number | null {
  if (
    !Number.isFinite(outputTokens) ||
    outputTokens < 20 ||
    firstTokenMs == null ||
    !Number.isFinite(firstTokenMs) ||
    firstTokenMs < 0 ||
    !Number.isFinite(durationSeconds) ||
    durationSeconds <= 0
  ) {
    return null
  }

  const generationMs = durationSeconds * 1000 - firstTokenMs
  if (
    generationMs < 500 ||
    formatUseTime(firstTokenMs / 1000) === formatUseTime(durationSeconds)
  ) {
    return null
  }

  const rate = (outputTokens * 1000) / generationMs
  return rate > outputTokens ? null : rate
}
