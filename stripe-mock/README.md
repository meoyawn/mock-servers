# Stripe billing fixture

An in-process Go HTTP handler for billing E2E tests. Start it on a fresh local
port with unique credentials per environment and point the official Stripe SDKs
at its origin; production keeps Stripe's default origin.

Supported boundaries are Customers (including credit balances and their
currency), customer balance transactions (created with a description and
metadata, listed newest first with `limit` and `starting_after`),
Subscriptions, Checkout Sessions, Customer Portal update confirmations, and
Events. Prices come from `Config.Prices`. Unknown operations fail explicitly.
Resource IDs and idempotency receipts belong to one environment; tests use
separate customers rather than resetting shared state.

Checkout and Portal URLs serve local HTML forms. Submitting a form changes the
provider state and sends an HMAC-signed subscription webhook to the running API
before redirecting. A failed webhook returns 502; resubmitting the same session
redelivers the same event without charging or changing the subscription again.
API-created subscriptions do not automatically deliver webhooks, allowing tests
to send delayed snapshots explicitly and verify reconciliation of current state.

A Checkout Session keeps `payment_method_collection` and
`subscription_data[trial_period_days]`, and echoes the latter under a
`subscription_data` field that real Stripe does not return. With `always`, the
hosted page requires a card even when nothing is due. Completing a session with
a trial creates a `trialing` subscription whose `trial_end` closes its first
period; its zero-amount first invoice leaves the customer's credit untouched.
The fixture sends no invoice events: tests post `invoice.paid` themselves.

This fixture models a subscription billing contract, not Stripe's card
processing, tax, fraud detection, or automatic payment retry engines.
