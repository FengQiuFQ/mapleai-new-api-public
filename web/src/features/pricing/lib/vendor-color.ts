// Public vendor accents shared by the price-table selection and its paid zone.
const VENDOR_ACCENTS = new Map([
  ['anthropic', '#f97316'],
  ['claude', '#f97316'],
  ['openai', '#22c55e'],
  ['gpt', '#22c55e'],
  ['antigravity', '#a855f7'],
  ['gemini', '#3b82f6'],
  ['google', '#3b82f6'],
  ['grok', '#71717a'],
  ['xai', '#71717a'],
  ['kimi', '#ec4899'],
  ['moonshot', '#ec4899'],
  ['zhipu', '#6366f1'],
  ['zhipu glm', '#6366f1'],
  ['glm', '#6366f1'],
  ['deepseek', '#14b8a6'],
  ['minimax', '#f43f5e'],
  ['composite', '#06b6d4'],
])

export function getPaidPriceAccent(vendor?: string): string {
  return (
    VENDOR_ACCENTS.get(vendor?.trim().toLowerCase() ?? '') ?? 'var(--primary)'
  )
}
