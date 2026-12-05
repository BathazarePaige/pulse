# Go Microservices: Build a Real SaaS Backend

The code from the YouTube course **Go Microservices: Build a Real SaaS Backend**. Every line was typed on camera and every decision is explained in
the videos.

- ▶ **The course on YouTube**: _link coming soon_
- ▶ **In chapters, with your progress saved**: _link coming soon_

## Follow along: one branch per episode

Each episode ends with a commit, and each episode has its own branch holding the code **as it is at the end of that
episode**. To start an episode where the video starts, check out the previous episode's branch:

```bash
git clone https://github.com/dev-marker/pulse.git
cd pulse
git checkout ep01   # the code at the end of episode 1, where episode 2 begins
```

`main` holds the latest episode plus this README.

| Branch | Episode | What we build |
|---|---|---|
| [`ep01`](https://github.com/dev-marker/pulse/tree/ep01) | 1. What a Real SaaS Backend Is | The service kit, Postgres, and identity with health checks |
| [`ep02`](https://github.com/dev-marker/pulse/tree/ep02) | 2. Services That Talk | Protobuf contracts, ConnectRPC, and the gateway in front of identity |
| [`ep03`](https://github.com/dev-marker/pulse/tree/ep03) | 3. Tenants That Never Leak | Postgres with Row-Level Security, and a role per service |
| [`ep04`](https://github.com/dev-marker/pulse/tree/ep04) | 4. Tenant Context Everywhere | Signed internal tokens from the gateway, verified by every service |
| [`ep05`](https://github.com/dev-marker/pulse/tree/ep05) | 5. Sign-up and Sessions | Sign-up, argon2id passwords, sessions in a cookie, and login throttling |
| [`ep06`](https://github.com/dev-marker/pulse/tree/ep06) | 6. Teams, Roles and Permissions | Permissions declared per RPC, invitations, custom roles, and the last owner |
| [`ep07`](https://github.com/dev-marker/pulse/tree/ep07) | 7. Two-Factor and Single Sign-On | Two-factor login, and single sign-on per organization |
| [`ep08`](https://github.com/dev-marker/pulse/tree/ep08) | 8. Events You Can Trust | JetStream, a transactional outbox, and consumers that handle an event once |
| [`ep09`](https://github.com/dev-marker/pulse/tree/ep09) | 9. The Product: Monitors and Checks | Monitors and checks per tenant, an HTTP probe with timings, and an egress guard |
| [`ep10`](https://github.com/dev-marker/pulse/tree/ep10) | 10. Scheduling Checks at Scale | Checks on a schedule, a JetStream work queue, prober workers, and dead letters |
| [`ep11`](https://github.com/dev-marker/pulse/tree/ep11) | 11. Noisy Neighbours | Fair claiming per tenant, backpressure, a cap on turns in flight, and an outbox sweep |
| [`ep12`](https://github.com/dev-marker/pulse/tree/ep12) | 12. Plans and Subscriptions | Money as whole cents, a catalog, subscription states, trials, and proration |
| [`ep13`](https://github.com/dev-marker/pulse/tree/ep13) | 13. Durable Workflows with Temporal | Durable subscription workflows with Temporal: trials, renewals, signals and a versioned reminder |
| [`ep14`](https://github.com/dev-marker/pulse/tree/ep14) | 14. Invoices and Getting Paid | Invoices with gapless numbers, a payment provider interface, payfake, signed webhooks, and a Stripe adapter |
| [`ep15`](https://github.com/dev-marker/pulse/tree/ep15) | 15. Failed Payments and Dunning | Dunning with retries, emails, suspension at the gateway, and recovery |
| [`ep16`](https://github.com/dev-marker/pulse/tree/ep16) | 16. Entitlements | Plans as limits and features, a cached client, limits in monitor, an SSO gate and overrides |
| [`ep17`](https://github.com/dev-marker/pulse/tree/ep17) | 17. Feature Flags | Flags in every service, stable rollouts, a kill switch, and HEAD checks behind one |
| [`ep18`](https://github.com/dev-marker/pulse/tree/ep18) | 18. Usage Metering | Usage events counted once in ClickHouse, in batches, with hourly rollups and a usage API |
| [`ep19`](https://github.com/dev-marker/pulse/tree/ep19) | 19. Quotas and Overage | Quotas in Redis with hard and soft limits, alerts, reconciliation, and overage on the next invoice |
| [`ep20`](https://github.com/dev-marker/pulse/tree/ep20) | 20. Notifications | Deliveries with retries, templates, preferences, a live inbox, alerts that don't flap, and identity's emails |
| [`ep21`](https://github.com/dev-marker/pulse/tree/ep21) | 21. Outbound Webhooks | Outbound webhooks, signed the Standard Webhooks way, with retries, a delivery log, replay, automatic disabling and secret rotation |
| [`ep22`](https://github.com/dev-marker/pulse/tree/ep22) | 22. A Public API and API Keys | A public API from an OpenAPI contract, with API keys, problem details, cursor pagination and deprecation headers |
| [`ep23`](https://github.com/dev-marker/pulse/tree/ep23) | 23. Rate Limits and Idempotency | Token-bucket rate limits in Redis, idempotency keys, a generated client and an API reference page |
| [`ep24`](https://github.com/dev-marker/pulse/tree/ep24) | 24. Onboarding and Offboarding a Tenant | Tenant states, onboarding and offboarding as Temporal workflows with compensation, and one person in several organizations |
| [`ep25`](https://github.com/dev-marker/pulse/tree/ep25) | 25. The Audit Trail | A tamper-evident audit trail per tenant, recorded through every service's outbox, with signed checkpoints, an API, and an export the CLI verifies offline |
| [`ep26`](https://github.com/dev-marker/pulse/tree/ep26) | 26. Encryption and Data Rights | Envelope encryption with a key per tenant, secrets sealed and moved over live, key rotation, and erasure as a workflow across every service |
| [`ep27`](https://github.com/dev-marker/pulse/tree/ep27) | 27. Data Export and Retention | A customer's full copy as a workflow across every service, with a signed link that expires, and retention: one policy per service and a job that prunes in batches |
| [`ep28`](https://github.com/dev-marker/pulse/tree/ep28) | 28. Analytics and Reporting | Check results in ClickHouse, shipped in batches and stored once, with rollups, a report API, a backfill, and a week of checks in Postgres, partitioned by day |
| [`ep29`](https://github.com/dev-marker/pulse/tree/ep29) | 29. SaaS Metrics | Pulse's own numbers from every subscription change, kept for good from an opening balance: MRR and its movements, churn, trial conversion, a staff-only metrics API and CLI, a Grafana dashboard, and weekly reports on Temporal schedules |
| [`ep30`](https://github.com/dev-marker/pulse/tree/ep30) | 30. Platform Administration | A staff-only admin service, a second token issuer, holds, audited access to a customer's account, and credits |
| [`ep31`](https://github.com/dev-marker/pulse/tree/ep31) | 31. Observability | Traces, logs and metrics through OpenTelemetry, set up once in the kit: one trace across Connect, the database, the outbox, NATS and Temporal; logs that carry it; lag gauges; and an objective with a burn-rate alert |
| [`ep32`](https://github.com/dev-marker/pulse/tree/ep32) | 32. Under Load | A k6 load test of our customers; profiles on a private port; a pool size per service; key lookups the gateway remembers; one deadline per request; retries with a budget; and an in-flight limit |
| [`ep33`](https://github.com/dev-marker/pulse/tree/ep33) | 33. Shipping to Kubernetes | One image for every service; a kind cluster and a Helm chart; migrations as a Job; probes; calls spread over every copy; a connection budget; a stop that drains first; and an autoscaler |
| [`ep34`](https://github.com/dev-marker/pulse/tree/ep34) | 34. Ready for Production | Services prove who they are, and calls name their callers; a NATS user per service; goose's table and the SSO issuer closed; backups, a restore and a weekly drill; make ci and a workflow; sqlc regenerated; the head-checks flag removed |

## Run it

You need Go 1.27 or newer, Docker, and `make`.

```bash
make up        # Postgres, NATS, Redis, Temporal, ClickHouse and the rest, in Docker Compose
make migrate   # every service's database migrations
make run-gateway   # then, each in its own terminal: make run-identity, make run-monitor, …
make test      # unit tests, and integration tests when the Compose stack is running
```

The gateway listens on `http://localhost:8080`. Requests to try are in `api/*.http` (the VS Code REST Client
extension runs them). Earlier branches have fewer services: the Makefile of the branch you're on shows what it runs.

## License

MIT, see [LICENSE](LICENSE).
