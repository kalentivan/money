AcquireMock by ashfromsky, vendored from commit
26f47bc68f7b6079fe424c21982533f018320c4c.
https://github.com/ashfromsky/acquiremock/tree/26f47bc68f7b6079fe424c21982533f018320c4c

Original license is in LICENSE. Original card forms, checkout, OTP, storage and
webhook signer are retained. The ticketing extension adds authenticated invoice
idempotency, lookup and full refund, currency in webhooks, durable webhook retry,
local cookie/OTP configuration, and checks of payment state in the OTP flow.
Only text sources required by the service are vendored; upstream demo videos and
example clients are excluded. Acquiring remains a separate service and database.
