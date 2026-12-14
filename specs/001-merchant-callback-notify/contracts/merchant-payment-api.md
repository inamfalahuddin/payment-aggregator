# Contract: Merchant payment API changes

Update `internal/docs/openapi.yaml` accordingly.

## POST `/v1/payments` — new optional field

```json
{
  "order_id": "ORD-1001",
  "amount": 150000,
  "channel": "QRIS",
  "callback_url": "https://merchant.example/payments/callback",
  "customer": { "name": "Budi", "email": "budi@example.com" }
}
```

| Field | Rule |
|-------|------|
| `callback_url` | Optional. `https://` (http allowed only when `app_env=development`), host required, ≤ 2048 chars, host not `localhost` nor a private/loopback/link-local IP literal. Omitted/empty → merchant's default webhook URL is used. |

Invalid → `400 VALIDATION_ERROR` "callback_url …", no payment created, no vendor call made (validate before dispatch).

`callback_url` participates in the idempotency request hash (it is part of the body).

## Responses — GET/POST `/v1/payments[/:id]`

Transaction objects gain `"callback_url"` (omitted when empty).
