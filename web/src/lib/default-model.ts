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
/** Review-only models are not interactive chat defaults, including vendor aliases. */
export function isReviewOnlyModel(model: string): boolean {
  return model.trim().split('/').at(-1)?.toLowerCase() === 'codex-auto-review'
}

/** Text setup must not preselect a task, image, embedding or audio-only model. */
export function isGuideTextModel(model: string): boolean {
  return (
    !isReviewOnlyModel(model) &&
    !/(?:embedding|rerank|whisper|tts|dall-e|(^|[-_/.])(?:image|audio|speech|transcribe|sora|veo|flux|sdxl|stable-diffusion|midjourney)(?:[-_/.]|$))/i.test(
      model
    )
  )
}

const numericVersion = new Intl.Collator('en', { numeric: true })

/** Prefer a newer available GPT version; preserve catalogue order for ties and other families. */
export function pickDefaultTextModel(available: readonly string[]): string {
  let preferred = ''
  let highestVersion = ''
  for (const model of available) {
    if (!isGuideTextModel(model)) continue
    if (!preferred) preferred = model
    const version = /(?:^|\/)gpt-(\d+(?:\.\d+)*)(?:-|$)/i.exec(model)?.[1]
    if (
      version &&
      (!highestVersion || numericVersion.compare(version, highestVersion) > 0)
    ) {
      preferred = model
      highestVersion = version
    }
  }
  return preferred
}
