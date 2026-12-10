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
/** Prefer the precise duration while keeping legacy log rows readable. */
export function getDurationMilliseconds(
  durationSeconds: number,
  durationMs?: number
): number {
  if (durationMs != null && Number.isFinite(durationMs) && durationMs >= 0) {
    return durationMs
  }
  return Number.isFinite(durationSeconds) && durationSeconds >= 0
    ? durationSeconds * 1000
    : 0
}

/** Use the recorded post-first-token interval, independently of whole-request TPS. */
export function getPostFirstTokenRate(
  outputTokens: number,
  firstTokenMs: number | null | undefined,
  durationSeconds: number,
  durationMs?: number
): number | null {
  if (
    !Number.isFinite(outputTokens) ||
    outputTokens <= 0 ||
    firstTokenMs == null ||
    !Number.isFinite(firstTokenMs) ||
    firstTokenMs < 0
  ) {
    return null
  }

  const generationMs =
    getDurationMilliseconds(durationSeconds, durationMs) - firstTokenMs
  if (generationMs <= 0) return null

  const rate = (outputTokens * 1000) / generationMs
  return Number.isFinite(rate) ? rate : null
}

/** Streaming rates exclude the first-token wait; nonstream rates use the full request. */
export function getOutputTokenRate(
  outputTokens: number,
  isStream: boolean,
  firstTokenMs: number | null | undefined,
  durationSeconds: number,
  durationMs?: number
): number | null {
  if (isStream) {
    return getPostFirstTokenRate(
      outputTokens,
      firstTokenMs,
      durationSeconds,
      durationMs
    )
  }
  const duration = getDurationMilliseconds(durationSeconds, durationMs)
  if (!Number.isFinite(outputTokens) || outputTokens <= 0 || duration <= 0) {
    return null
  }
  const rate = (outputTokens * 1000) / duration
  return Number.isFinite(rate) ? rate : null
}
