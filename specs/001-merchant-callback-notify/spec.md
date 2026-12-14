# Feature Specification: Merchant Callback URL & Manual Notify

**Feature Branch**: `001-merchant-callback-notify`

**Created**: 2026-12-10

**Status**: Draft

**Input**: User description: "tolong buatkan kolom callback_url atau webhook_url pada table transaction.inbound dan transaction.outbound. karena itu arah callbcack yg ditentukan ke merchant. setelah kolom itu sudah dibuat, pastikan untuk ui nya terdapat tombol notify yg berfungsi untuk mengirim ulang callback/notify jika terjadi kendala secara manual"

## Context

Every payment (money in) and every settlement/disbursement (money out) should tell the merchant what happened by calling the merchant's callback address. Today the address exists only once per merchant account, so there is no record of *which* address a given transaction was meant to notify, and operators have no way to re-send a notification when the merchant's system was down or rejected it.

Current state found in the codebase: the merchant account already holds a webhook address and signing secret, and status changes are published as internal events, but no component delivers those events to the merchant yet.

## Clarifications

### Session 2026-12-10

- Q: Should this feature build automatic callback delivery (with retries), or only the manual Notify button? → A: Both — automatic delivery with retries, plus manual Notify as fallback.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Each transaction records where its callback goes (Priority: P1)

When a payment or a settlement/disbursement is created, the system records the callback address that applies to that transaction. A merchant may give a specific callback address when it creates a payment; otherwise the merchant account's default address is used. Operators can see that address on the transaction.

**Why this priority**: Everything else (sending, re-sending, auditing) depends on knowing the destination per transaction. It also preserves the address that was in force at the time, even if the merchant changes its default later.

**Independent Test**: Create one payment with a callback address in the request and one without; confirm the first shows the given address and the second shows the merchant's default. Run a settlement and confirm the outbound record shows the merchant's default.

**Acceptance Scenarios**:

1. **Given** a merchant with a default callback address, **When** it creates a payment and supplies its own callback address, **Then** the payment record stores the supplied address.
2. **Given** a merchant with a default callback address, **When** it creates a payment without supplying one, **Then** the payment record stores the merchant's default address.
3. **Given** a merchant with no default address, **When** it creates a payment without supplying one, **Then** the payment is still created and its callback address is empty.
4. **Given** a merchant supplies an address that is not a valid HTTPS URL (or points to a private/internal network), **When** it creates a payment, **Then** the request is rejected with a validation error and no payment is created.
5. **Given** a settlement or disbursement is created for a merchant, **When** the record is written, **Then** it stores the merchant's default callback address at that moment.
6. **Given** the merchant later changes its default address, **When** an operator views an older transaction, **Then** the older transaction still shows the address it was created with.

---

### User Story 2 - Operator re-sends a callback manually with a "Notify" button (Priority: P1)

On the transaction page of the admin dashboard, for both incoming (inbound) and outgoing (outbound) transactions, an operator sees a **Notify** button. Pressing it sends the transaction's current status to its callback address once more, and the operator immediately sees whether the merchant accepted it.

**Why this priority**: This is the explicit operational need: recover from merchant-side outages or rejected callbacks without engineering help.

**Independent Test**: Point a transaction's callback address at a test receiver, press Notify in the dashboard, and confirm the receiver gets exactly one signed notification and the dashboard shows the result.

**Acceptance Scenarios**:

1. **Given** a transaction with a callback address, **When** the operator presses Notify and confirms, **Then** one notification containing the transaction's current status is sent and the dashboard shows "sent" with the merchant's response code.
2. **Given** the merchant endpoint returns an error or does not respond in time, **When** the operator presses Notify, **Then** the dashboard shows "failed" with the reason, and the transaction can be notified again.
3. **Given** a transaction with no callback address, **When** the operator views it, **Then** the Notify button is disabled with an explanation ("no callback URL").
4. **Given** a notification is in progress for a transaction, **When** the operator presses Notify again, **Then** no second notification is sent until the first finishes.
5. **Given** an operator without permission to trigger notifications, **When** they view a transaction, **Then** the Notify button is not available.

---

### User Story 3 - Callback delivery history per transaction (Priority: P2)

On the transaction detail view, the operator sees the history of notification attempts for that transaction: when, to which address, automatic or manual, who triggered it (for manual), the result and the merchant's response code.

**Why this priority**: Operators need evidence when a merchant claims it never received a callback, and need to know whether re-sending is necessary before pressing Notify.

**Independent Test**: Trigger two manual notifications (one succeeding, one failing) and confirm both appear in the transaction's history with correct details.

**Acceptance Scenarios**:

1. **Given** a transaction with past notification attempts, **When** the operator opens its detail view, **Then** all attempts are listed newest first with time, address, trigger type, actor, result and response code.
2. **Given** a transaction list, **When** the operator views it, **Then** each row shows the latest notification result (e.g. sent / failed / never sent) so problem transactions can be spotted.

---

### User Story 4 - Automatic callback on status change (Priority: P1)

When a transaction reaches a status the merchant must know about, the system sends the notification to the transaction's callback address automatically, retrying a limited number of times on failure. Manual Notify is the fallback when automatic retries are exhausted.

**Why this priority**: Automatic delivery to merchants does not exist in the system today; without it merchants only learn about payments when an operator presses Notify. Confirmed in scope (clarification Q1: A).

**Independent Test**: Move a payment to SUCCESS via a vendor callback and confirm the merchant test receiver gets a signed notification without operator action.

**Acceptance Scenarios**:

1. **Given** a payment changes to a final status, **When** the change is recorded, **Then** a notification is sent to the payment's callback address without operator action.
2. **Given** the merchant endpoint fails, **When** automatic delivery runs, **Then** it retries with increasing delays up to a fixed limit and records each attempt.

---

### Edge Cases

- Callback address empty on a transaction → nothing is sent automatically; Notify is disabled.
- Callback address that resolves to a private, loopback or internal address → delivery is refused and recorded as failed (protection against server-side request forgery), both at creation and at send time.
- Merchant endpoint slow or hanging → each attempt is bounded by a timeout and recorded as failed.
- Merchant endpoint redirects → redirects are not followed; recorded as failed with the redirect code.
- Two operators press Notify on the same transaction at the same time → only one notification is sent at a time.
- Merchant receives the same notification more than once (manual + automatic) → each notification carries a stable identifier and the transaction's current status so the merchant can de-duplicate.
- Existing transactions created before this feature → their callback address is filled from the merchant's current default once, so they can be notified.
- Merchant account has no signing secret → the notification is not sent and the attempt is recorded as failed ("merchant has no signing secret"), because unsigned callbacks about money movements are unsafe.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: Each incoming transaction (payment) MUST store the callback address that applies to it.
- **FR-002**: Each outgoing transaction (settlement / disbursement) MUST store the callback address that applies to it.
- **FR-003**: The merchant payment-creation request MUST accept an optional callback address; when given and valid it MUST be stored on the payment.
- **FR-004**: When no callback address is given, the system MUST store the merchant account's default callback address at creation time; if the merchant has none, the stored address is empty.
- **FR-005**: The system MUST reject a callback address that is not HTTPS (HTTP allowed only in the development environment), is longer than 2048 characters, or targets a private/loopback/link-local network.
- **FR-006**: The stored address MUST NOT change when the merchant later changes its default address.
- **FR-007**: Existing transactions MUST be back-filled with the merchant's current default address.
- **FR-008**: The admin dashboard transaction views (inbound and outbound tabs, list and detail) MUST show each transaction's callback address.
- **FR-009**: The admin dashboard MUST provide a Notify action on each inbound and outbound transaction that sends the transaction's current status to its callback address.
- **FR-010**: The Notify action MUST ask for confirmation, MUST show the result (success/failure, response code, reason) to the operator, and MUST prevent concurrent duplicate sends for the same transaction.
- **FR-011**: The Notify action MUST be disabled when the transaction has no callback address.
- **FR-012**: Only authenticated dashboard users with permission to act on transactions MUST be able to trigger Notify.
- **FR-013**: Every notification MUST be signed with the merchant's signing secret so the merchant can verify it, and MUST include a unique notification identifier, the transaction identifiers (transaction id, merchant order id), the status, amounts and the time of the event.
- **FR-014**: Every notification attempt (automatic or manual) MUST be recorded with time, destination, trigger type, triggering operator (for manual), result, merchant response code and a short error reason.
- **FR-015**: The transaction detail view MUST show the notification attempt history; the list view MUST show the latest notification result.
- **FR-016**: Each attempt MUST be bounded by a timeout and MUST NOT follow redirects.
- **FR-017**: The system MUST automatically send a notification when an incoming transaction reaches SUCCESS, FAILED, EXPIRED, CANCELLED, PARTIALLY_REFUNDED or REFUNDED (each partial refund is its own notification), and when an outgoing transaction reaches SUCCESS or FAILED.
- **FR-018**: Automatic delivery MUST retry failed attempts with increasing delays, up to a fixed number of attempts (default 6 attempts over roughly 24 hours), then stop and mark the transaction's notification as failed so an operator can use Notify.
- **FR-019**: A successful manual Notify MUST stop any automatic retries still pending for the same transaction status.
### Key Entities

- **Inbound transaction (payment)**: gains a *callback address* attribute and a *latest notification result* summary.
- **Outbound transaction (settlement / disbursement)**: gains a *callback address* attribute and a *latest notification result* summary.
- **Merchant account**: existing default callback address and signing secret; source of the default.
- **Notification attempt**: one delivery try for one transaction — which transaction (inbound or outbound), destination address, trigger (automatic/manual), operator (if manual), payload identifier, result, response code, error reason, time.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: 100% of transactions created after release show a callback address whenever the merchant supplied one or has a default.
- **SC-002**: An operator can re-send a callback for any transaction in under 30 seconds from opening the transaction page, without engineering help.
- **SC-003**: The operator sees the outcome of a manual notify within 15 seconds of pressing the button (bounded by the send timeout).
- **SC-004**: 100% of notification attempts appear in the transaction's history.
- **SC-005**: Zero duplicate notifications are sent from a single Notify press or from simultaneous presses on the same transaction.
- **SC-006**: Support requests to engineering for "please resend the callback" drop to zero after release.

## Assumptions

- The default callback address for a transaction comes from the merchant account's existing webhook address; the per-transaction field is a snapshot of it (or of the address given in the request).
- Outbound transactions (settlements/disbursements) are created by the system, not by a merchant request, so they always use the merchant default.
- The notification payload content and signing scheme follow common payment-gateway practice (HMAC signature over the body, with timestamp); exact format is decided in planning and documented for merchants.
- "Permission to act on transactions" reuses the existing dashboard authentication; if the dashboard has no role separation, every signed-in dashboard user may press Notify.
- Manual Notify always sends the transaction's **current** status, not a replay of an older event.
- Notification attempt history is retained for at least as long as the transaction itself.
- Operators do not edit the callback address from the dashboard in this feature.
