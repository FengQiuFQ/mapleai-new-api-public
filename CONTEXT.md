# Accounts and inference access

## Language

**User group**: An account membership with channel permissions, optional model permissions and channel-specific prices.
_Avoid_: Pricing-only group, routing group when referring to an account.

**Channel group / route**: A selectable inference service and its underlying channel pool, to which an API key can bind.
_Avoid_: User group when referring to a model service.

**Personal multiplier**: A per-account price lower than the group price. It does not grant access.

**Base multiplier**: The public channel price before group and personal discounts.

**Default user group**: The membership assigned to an account with no explicitly selected group.
