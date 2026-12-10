# {{SITE_NAME}} — Agent configuration guide

Help the user connect their coding agent, editor, or SDK to **{{SITE_NAME}}**.
Console: {{CONSOLE}}. Inference API: {{API}}.
Reply in the user's language, keep explanations short, and use live model IDs.

## 1. Choose the setup path

Ask which client to configure (Claude Code, Codex, Cursor, OpenCode, Gemini CLI,
or an OpenAI / Anthropic / Google GenAI SDK) and whether stability or price is
their priority. Inspect existing configuration first and merge only the selected
provider fields; preserve other providers, MCP servers, tools, and preferences.
Back up a config file before editing it.

There are two different credentials:

- **Access token (`nap_...`)**: account automation using console `/api/*` routes.
  Create it at **{{CONSOLE}}/profile** → basic profile → **Access tokens** →
  **Create access token**. Select `profile:read`, `usage:read`, and `api_key:read`
  for account, model, health, and existing key metadata. If the user asks you to
  create or update inference keys, additionally select `api_key:write`.
  Choose an expiry and finish the existing security verification. The plaintext
  is shown once. Use a private local file or secret input; do not echo it.
- **Inference API key (`sk-...`)**: the credential installed in the client.
  Create or select one at **{{CONSOLE}}/keys**. An inference key does not grant
  access to account management routes.

If the user supplies an inference key, configure it directly after model
discovery; an access token is optional for this path. If they supply neither,
give the exact links above and ask them to provide a private credential file.
Do not ask for their account password, browser cookies, or browser session JWT.

Keep all credentials out of chat output, logs, URLs, Git, command-line arguments,
and committed config files. Store them in the user's local config with restricted
permissions (0600 on Unix or an equivalent Windows ACL). Never install a `nap_`
access token as a model inference key. The copied setup instruction and this
public document contain no account credential.

## 2. Read current account, models, prices, and service health

Send the access token only as `Authorization: Bearer <access_token>` to
**{{CONSOLE}}**. Decode JSON and require `success: true`, including on HTTP 200.
Do not print complete response bodies containing account details or credentials.

| Method and path | Purpose | Access-token scope |
| --- | --- | --- |
| `GET /api/status` | Public site configuration | Public |
| `GET /api/user/self` | Account status, balance, quota unit | `profile:read` |
| `GET /api/user/self/groups` | Currently selectable groups, descriptions, effective ratios | `profile:read` |
| `GET /api/user/models` | Models available to the account | `profile:read` |
| `GET /api/pricing` | Model/group pricing and pricing rules | Any valid access token |
| `GET /api/service-status?range=90m` | Group availability, latency, recent samples | Any valid access token |
| `GET /api/token/?p=1&size=100` | Masked inference key metadata, group and model restrictions | `api_key:read` |
| `GET /api/log/self/stat` | Account usage summary | `usage:read` |

Use the response as returned; group IDs here are **group strings**, not numeric
IDs. `/api/pricing` exposes model rows in `data` and group information alongside
them, including `group_ratio`, `usable_group`, and `group_catalog`. Respect
group-specific prices, context tiers, and peak/valley periods when present.
Quote prices with their returned currency and units; do not infer the wallet
currency from an inference protocol's USD pricing.

Recommend at most three currently selectable groups compatible with the chosen
client/model. Prefer healthy availability, then latency and price according to
the user's preference. Report “no recent samples” when there is no health data;
do not invent availability, cache metrics, model IDs, or an automatic reroute.
If a route is hidden or unavailable, do not select it for a new key. Existing
keys can have a restricted model list, so verify discovery with the final key.
Never return private channel IDs, provider credentials, or service addresses.

## 3. Select or create an inference key

Existing key metadata is masked. Prefer the user's supplied inference key or
one newly created for the requested tool; do not rotate an existing key or reveal
another key as a side effect of setup. The console at {{CONSOLE}}/keys supports
one-time creation receipts and existing secret-management verification.

With `api_key:write` and the user's request to create a key, use the existing
creation contract (all URLs are under **{{CONSOLE}}**):

1. Build JSON with a fresh random `request_id` (UUID), `name`, the chosen `group`
   string, `expired_time` (Unix seconds, or -1), `unlimited_quota` (boolean),
   `remain_quota` (integer quota units if limited), `model_limits_enabled`,
   `model_limits` (comma-separated model IDs), and `cross_group_retry: false`.
   Apply the user's requested quota/expiry; ask before choosing an unlimited key.
2. `POST /api/token/prepare-create` with the exact JSON bytes. It returns
   `data.state` and a digest-bound `data.operation`. Preserve both unchanged.
3. If `state.required` is true, the original account verification policy applies.
   Let the user complete it through the existing secure console operation or
   their established verification integration. Do not weaken the policy or
   reuse login/device approval. A proof must match this access token's identity,
   the returned operation/context, and the original JSON bytes.
4. `POST /api/token/` with those same JSON bytes, adding `X-Security-Proof` only
   when the matching verification produced one. Read the newly created
   plaintext from `data.key` once and prefix `sk-` if absent. Store it privately.
   A replay receipt is masked; do not treat it as a usable plaintext credential
   or create repeated keys to recover a lost receipt.

If the create response times out or its outcome is uncertain, retain the original
`request_id`, exact JSON bytes, operation, and context. Reconcile that same
request through the existing create contract and its required verification;
do not start a second issuance with a new ID. A masked replay can identify the
created key but cannot restore its plaintext. Report its ID/name and the console
key page to the user, and let them choose verified rotation or revocation before
creating another key. Keep any local reconciliation record private.

For smart grouping only when the user requests it, use `group: "auto"`,
`auto_groups: ["<real-group>", "<real-group>"]`, and the chosen
`cross_group_retry` setting. Keep single-group routing as the default.

With write permission, `PATCH /api/token/{id}` updates allowed metadata and
`DELETE /api/token/{id}` revokes the user's key. Only do those operations when
requested. Read-only tokens stay read-only. On 401/403 or
`SECURITY_PROOF_REQUIRED`, explain the specific missing scope/verification and
use the existing console; never retry blindly or request broader account/admin
permissions. At {{CONSOLE}}/profile the user can edit scopes or revoke the access
token after setup. Account management and inference remain separate.

## 4. Configure the chosen tool

Use a real discovered model as `<MODEL_ID>` and the inference credential as
`<INFERENCE_KEY>`. Resolve the installed tool version and merge its existing
configuration. The manual guides at {{CONSOLE}}/connect provide selectable
keys/models, platform-specific commands, and supported one-click app imports.

The provider ID and credential variable below are specific to this destination.
Reuse them only after verifying that the existing entry uses this same API
address. If either identifier is already used for a different destination,
choose a new provider ID and a matching unused credential variable together.
Never overwrite a credential variable still used by another endpoint.

### Claude Code / Anthropic SDK

Use the **bare origin**, without `/v1`. Merge into `~/.claude/settings.json`:

```json
{
  "env": {
    "ANTHROPIC_BASE_URL": "{{API}}",
    "ANTHROPIC_AUTH_TOKEN": "<INFERENCE_KEY>",
    "ANTHROPIC_MODEL": "<MODEL_ID>"
  }
}
```

The client sends `POST {{API}}/v1/messages`. Anthropic SDKs use
`base_url="{{API}}"` and `api_key=<INFERENCE_KEY>`; send `anthropic-version` as
required by the SDK. Manual guide: {{CONSOLE}}/connect/claude-code.

### Codex CLI / IDE

Merge the provider into `~/.codex/config.toml`:

```toml
model = "<MODEL_ID>"
model_provider = "{{PROVIDER_ID}}"

[model_providers.{{PROVIDER_ID}}]
name = "{{SITE_NAME}}"
base_url = "{{API}}/v1"
wire_api = "responses"
env_key = "{{PROVIDER_ENV}}"
```

Set `{{PROVIDER_ENV}}` locally to the inference key. The provider must use
Responses (`POST /v1/responses`), not Chat Completions.
Manual guide: {{CONSOLE}}/connect/codex.

### Cursor

Open Settings → Models, enable the OpenAI API key, set the key and override
OpenAI Base URL to `{{API}}/v1`, and add the exact discovered model ID.
Manual guide: {{CONSOLE}}/connect/cursor.

### OpenCode

Merge a provider into the installed version's `opencode.json`:

```json
{
  "$schema": "https://opencode.ai/config.json",
  "provider": {
    "{{PROVIDER_ID}}": {
      "npm": "@ai-sdk/openai-compatible",
      "name": "{{SITE_NAME}}",
      "options": {
        "baseURL": "{{API}}/v1",
        "apiKey": "{env:{{PROVIDER_ENV}}}"
      },
      "models": { "<MODEL_ID>": { "name": "<MODEL_ID>" } }
    }
  },
  "model": "{{PROVIDER_ID}}/<MODEL_ID>"
}
```

Set `{{PROVIDER_ENV}}` locally. Manual guide: {{CONSOLE}}/connect/opencode.

### Gemini CLI / Google GenAI SDK

Set `GOOGLE_GEMINI_BASE_URL={{API}}`, `GEMINI_API_KEY=<INFERENCE_KEY>`, and the
chosen model. Use the bare origin; the SDK adds
`/v1beta/models/<MODEL_ID>:generateContent` or `:streamGenerateContent`.
Authenticate with `x-goog-api-key`. Manual guide: {{CONSOLE}}/connect/gemini-cli.

### OpenAI-compatible SDKs

Use `base_url="{{API}}/v1"` and `api_key=<INFERENCE_KEY>`. Chat clients call
`/v1/chat/completions`; Responses clients call `/v1/responses`.
For the JavaScript SDK the corresponding option is `baseURL`.

## 5. Verify and hand back

Discover models using `GET {{API}}/v1/models` with the inference key in the
Bearer header (Gemini: `GET {{API}}/v1beta/models` with `x-goog-api-key`).
Use only discovered model IDs allowed by the selected key/group.
Run a minimal protocol-specific request if the user requested a live inference
check; a model list alone proves discovery, not a successful generation.
If streaming is needed, verify a completed stream and a final usage event.
Distinguish account balance, key quota, rate limiting, unavailable models, and
service errors; use the returned code and omit private response details.

Finish with the configured client, group/model, config paths, and the actual
verification result. Remind the user where to revoke the optional access token.
Do not include credentials in the handoff.
