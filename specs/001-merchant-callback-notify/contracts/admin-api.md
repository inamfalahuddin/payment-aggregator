# Contract: Admin API (dashboard)

All routes under `/v1/admin`, guarded like the existing ones: `RequireInternalCIDR` + `RequireRole(ADMIN)` (`X-Admin-Role` header). Errors use the existing `middleware.WriteError` shape `{ "error": { "code", "message" } }`.

## POST `/v1/admin/transactions/:id/notify` — manual Notify, inbound
## POST `/v1/admin/outbound/:id/notify` — manual Notify, outbound

Request body: empty.

Sends the transaction's **current** status to its `callback_url` now and waits for the result (≤ 10 s send timeout).

**200 OK** (delivered or merchant rejected — both are a completed attempt):

```json
{
  "callback_id": "0193b7c2-…",
  "state": "SENT",                 
  "http_status": 200,
  "error": null,
  "duration_ms": 312,
  "callback_url": "https://merchant.example/callback"
}
```

`state` is `SENT` or `FAILED`; on `FAILED`, `error` holds the reason (`HTTP_500`, `TIMEOUT`, `REDIRECT_NOT_FOLLOWED`, `BLOCKED_ADDRESS`, `NO_SIGNING_SECRET`, …).

| Status | code | When |
|--------|------|------|
| 400 | `VALIDATION_ERROR` | `:id` not a UUID |
| 404 | `NOT_FOUND` | transaction does not exist |
| 409 | `NOTIFY_IN_PROGRESS` | another send (manual or automatic) for this transaction is in progress |
| 422 | `NO_CALLBACK_URL` | transaction has no `callback_url` |

Side effects: one `merchant_callbacks` row (`trigger=MANUAL`) + one attempt row; on `SENT`, pending AUTO jobs with the same `event_key` become `SUPERSEDED`.

## GET `/v1/admin/transactions/:id/callbacks` — history, inbound
## GET `/v1/admin/outbound/:id/callbacks` — history, outbound

**200 OK**, newest first:

```json
{
  "callback_url": "https://merchant.example/callback",
  "items": [
    {
      "callback_id": "…",
      "trigger": "MANUAL",
      "actor": "role=ADMIN;ip=10.0.0.5;req=…",
      "status_at_event": "SUCCESS",
      "state": "SENT",
      "attempt_count": 1,
      "next_attempt_at": null,
      "created_at": "…",
      "attempts": [
        { "attempt_no": 1, "url": "…", "http_status": 200, "error": null,
          "duration_ms": 312, "response_body": "OK", "created_at": "…" }
      ]
    }
  ]
}
```

## Changed: GET `/v1/admin/transactions` and GET `/v1/admin/outbound`

Each item gains:

```json
"callback_url": "https://merchant.example/callback",
"last_callback": { "state": "FAILED", "http_status": 503, "updated_at": "…" }
```

`last_callback` is `null` when nothing was ever sent.
