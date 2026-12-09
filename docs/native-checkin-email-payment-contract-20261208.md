# Native email, check-in and payment contract

Contract revision: 2026-12-08. Base site: `https://mapleai.dev`.
This document describes the server changes in this revision, not an Android
end-to-end acceptance result. Release identifiers belong in the deployment receipt.

## Registration email

The existing registration email endpoint and registration JSON fields are unchanged.
New registration codes are strings of exactly six ASCII digits, including leading
zeroes. The server uses uniform cryptographic randomness over `000000` to `999999`.
The ten-minute lifetime, attempt limit, tenant binding and single-use consumption
remain unchanged. Password-reset tokens, TOTP and invitation codes are unchanged.
Old hexadecimal registration codes must be resent after this release.

## Check-in verification

The existing v1 protocols add the scope `checkin`:

```text
POST /api/app/attestation/challenge
POST /api/app/attestation/verify
GET  /app/human-check?scope=checkin&nonce=<43-character canonical base64url>
GET  /app/human-check?scope=checkin&nonce=<nonce>&presentation=background
POST /api/user/checkin
GET  /api/user/checkin?month=YYYY-MM
```

Challenge/verify JSON fields and the exact signature message stay unchanged.
Only substitute `checkin` for the scope. TEE challenges and proofs each retain
their 60-second lifetime and atomic single consumption. The host, IP, tenant,
policy, package and signing-certificate checks are unchanged.

An authenticated check-in POST accepts one current verification mechanism:

- `X-Maple-Attestation`: a fresh `checkin` proof.
- `X-Turnstile-Token`: a fresh token with action `checkin`, when selected by status.
- `X-Cap-Token`: a fresh token from the `checkin` Cap challenge, when selected.

Do not combine mechanisms. Existing legacy-query/header conflict checks remain.
Login proofs do not authorize check-in; check-in proofs do not authorize login.
Proof never replaces account authentication. GET status remains authenticated
and needs no human proof. Check-in remains limited to one award per day.

The WebMessage v1 fields, fixed origin/main-frame boundary, 120-second page round,
background behavior and `maple.human.interaction` event are unchanged. All events
carry `scope: "checkin"` for this round. No additional provider is solved in parallel.
Human-gate failures retain `HUMAN_CHECK_REQUIRED`, `HUMAN_CHECK_FAILED`, and
`HUMAN_CHECK_UNAVAILABLE`; attestation issuance retains its existing errors.
Do not automatically replay a state-changing request.

## Payment API

Info, quote, create and order-query APIs require the existing real application
session. They never accept an inference key in place of that session.

### Info: GET /api/user/topup/info

Successful response is `{ "success": true, "message": "", "data": Info }`.
`Info` contains the following fields; render methods and amounts from this response,
not a client-maintained method list:

```ts
type Info = {
  epay_payment_mode: 'browser_submit'
  epay_usdt_payment_mode: 'native_qr'
  epay_order_statuses: ['pending', 'success', 'expired', 'failed']
  epay_pending_expires_in: null
  enable_online_topup: boolean
  enable_stripe_topup: boolean
  enable_creem_topup: boolean
  enable_waffo_topup: boolean
  enable_waffo_pancake_topup: boolean
  enable_redemption: boolean
  payment_compliance_confirmed: boolean
  payment_compliance_terms_version: string
  pay_methods: Array<{name: string; type: string; min_topup: string; color?: string}>
  min_topup: number
  stripe_min_topup: number
  waffo_min_topup: number
  waffo_pancake_min_topup: number
  amount_options: number[]
  custom_amount_max: number
  discount: Record<string, number>
  topup_link: string
  waffo_pay_methods: unknown[] | null
  creem_products: string
}
```

The verified production configuration before this release enabled Alipay, WeChat
and USDT only; other online providers were disabled. USDT has a minimum of 20.
The configured amount policy allows custom integers 1–10 and larger configured
presets. This release's defaults are `[10,30,60,100,200,480]`. Re-read live info:
an administrator's saved configuration takes precedence over defaults.

### Quote: POST /api/user/amount

```json
{"amount":30}
```

Success retains the existing shape, without requiring `success` to be present:

```json
{"message":"success","data":"30.00"}
```

The amount is an integer input; the quoted CNY amount is a decimal string.
Use the server quote instead of a client-side conversion. Validation failures
have `success:false` and an existing translated `message`/optional `code`.

### Create: POST /api/user/pay

```json
{"amount":30,"payment_method":"alipay"}
```

On success:

```ts
type Order = {
  order_id: string
  kind: 'topup' | 'subscription'
  amount: string
  currency: 'CNY'
  payment_method: 'alipay' | 'wxpay' | 'usdt'
  status: 'pending' | 'success' | 'expired' | 'failed'
  action?: 'browser_submit' | 'redirect'
  action_expires_at?: number // Unix seconds; browser continuation is 5 minutes
  ticket?: string           // Order-view capability, not an app/login JWT
  checkout_url?: string     // Added by this revision; success-only
  qr_code?: string          // Validated native wallet scan payload, when available
  usdt?: {amount: string; network: 'TRC20'; address: string; expires_at: number}
}
type Created = {success: true; message: 'success'; url: string; data: Order}
```

For `browser_submit`, open the returned `data.checkout_url` once in the browser.
It is the existing standalone payment page with an order-view ticket in the URL
fragment and `launch=1`. It is not the wallet or login page. The page clears its
fragment, reads only that order and natively POSTs `/app/payment/continue`; that
endpoint returns the signed native POST form to the cashier. No account session,
merchant secret, or gateway form is placed in the URL. No local HTML files or
external forwarding service are part of this production flow.

The existing link is ticket-scoped rather than a new opaque receipt endpoint:
`https://mapleai.dev/app/payment#ticket=<ticket>&launch=1`.
The view capability lasts 15 minutes; the browser continuation expires in 5.
Do not log the capability URL. Reopening it does not create another local order.
Once navigation reaches the service's cashier, that service's domain is visible.

For a validated `qr_code`, render that native payload in the native sheet.
For USDT, render `usdt.amount`, `network`, `address` and its exact expiry natively;
do not interpret a cashier URL as a USDT transfer QR. The fallback checkout URL
can display this same existing order, but USDT does not use browser-submit mode.

Creation failures retain `success:false`, `code`, `message` and possibly a minimal
`order` field. That field is not proof of a usable checkout. Do not open a success
sheet or silently repeat creation on a failed/unknown response. `data` is an order,
not the legacy gateway form-fields object. Top-level `url` remains the old same-site
form entry for compatibility, not a direct gateway URL.

### Query: GET /api/user/epay/orders/{order_id}?kind=topup

Success is `{ "success":true, "message":"", "data":Order }`, with only the
basic fields `order_id`, `kind`, `amount`, `currency`, `payment_method`, `status`.
Normal authenticated query does not reissue payment materials or create an order.
Persist the existing order association, not a newly created order on browser return.
Only server-confirmed `status: "success"` means credited. Opening a browser or
displaying a QR is not proof of payment. The signed callback, amount validation
and idempotent crediting remain unchanged.

## Verification boundaries

Focused server tests cover numeric codes and single use, check-in scope isolation,
provider conflict/replay and one award, and payment POST/private-field invariants.
The web bridge tests cover both Turnstile and Cap check-in rounds. These tests are
not a real Android sign-in, registration, check-in, or real payment acceptance.
