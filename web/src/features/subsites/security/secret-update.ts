/* Copyright (C) 2023-2026 QuantumNous. Licensed under AGPL-3.0-or-later. */

// Blank inputs preserve a stored secret. Clearing requires an explicit choice.
export function securitySecretUpdate(
  values: Record<string, string>,
  field: string
): Record<string, string> {
  if (values.secret_action === 'clear') return { [field]: '' }
  if (values.secret_action === 'replace' && values.new_secret) {
    return { [field]: values.new_secret }
  }
  return {}
}
