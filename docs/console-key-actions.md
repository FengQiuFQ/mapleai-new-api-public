# Console key actions

Product decision, 2026-12-13: the signed-in web console creates, copies and
imports personal API keys without an additional key-verification dialog.
The key-security panel and key-creation verification selector are removed.
This does not change sign-in, two-factor authentication or the native app's
independent `token.create` proof contract.

## Storage and access

- Authentication continues to use the key hash. New personal keys also save an
  AES-GCM-encrypted copy in `token_secrets`, using the existing durable
  installation key. Associated data binds user, tenant, key ID and credential
  version. No database plaintext or browser persistence is introduced.
- `POST /api/token/:id/key` returns the full value only to its owner with a live
  session. Listing, searching and model preview still return no usable secret.
  Rate limiting, tenant/team boundaries and `Cache-Control: no-store` remain.
- The console keeps plaintext in memory for at most 90 seconds, clearing it on
  account/session/tenant changes. Expiry simply causes another authenticated
  fetch; it does not require unlocking or rotating the key.
- Existing readable legacy credentials and matching native-app encrypted
  bindings are reused. Historical browser-only envelopes can be decrypted
  locally once. A hash-only key returns `TOKEN_KEY_RESTORE_REQUIRED`; submitting
  the original value to the same endpoint restores its encrypted copy only
  after the hash matches. Recovery never changes the key or existing bindings.

## UI

- Create submits the existing idempotent request directly; unknown outcomes
  keep the same request ID and JSON body on retry.
- Copy writes the full key to the clipboard directly. Clipboard failure shows
  the selectable value instead of a false success indication.
- CC Switch imports after an explicit click, using the selected key's allowed
  text models, public site name and API endpoint. The link is not embedded in
  persistent markup or sent to an external web service.
- The legacy secret endpoints remain for compatibility, but no console action
  sends a key-management proof or opens the removed security panel.
