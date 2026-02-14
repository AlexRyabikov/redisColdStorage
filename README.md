# Redis Hot State + Postgres Cold State Demo

This demo shows a practical `hot/cold` storage pattern for high-frequency counters:

- Hot state (frequent writes): Redis in-memory deltas.
- Cold state (durable truth): Postgres user profile and committed progress.

The UI is intentionally simple: one tap button and a few counters.

## Architecture

1. Frontend batches clicks and sends them to `POST /events/batch`.
2. API stores deltas in Redis:
   - `HINCRBY delta:{userId} clicks +N`
   - `HINCRBY delta:{userId} gold +N`
   - `SADD dirty_users {userId}`
3. Worker runs every `N` seconds:
   - picks a batch of users from `dirty_users`
   - reads their deltas
   - applies one Postgres transaction with batched updates
   - decrements acknowledged deltas in Redis

This reduces Postgres write amplification and keeps the app responsive under high click volume.

## Stack

- Go + Chi (`api`, `worker`)
- Redis 7
- Postgres 16
- React + Vite (`web`)
- Docker Compose

## Run

Create local env file first:

```bash
cp .env.example .env
```

Adjust ports and DB settings in `.env` if needed, then run:

```bash
docker compose up --build
```

Then open:

- UI: `http://localhost:5173`
- API health: `http://localhost:8080/healthz`
- API metrics: `http://localhost:8080/metrics`
- Worker metrics: `http://localhost:8081/metrics`

Key env variables:

- `API_HOST_PORT` - API host port (maps to container `8080`)
- `WEB_HOST_PORT` - web host port (maps to container `80`)
- `POSTGRES_HOST_PORT` - Postgres port exposed on host
- `POSTGRES_HOST`, `POSTGRES_PORT`, `POSTGRES_DB`, `POSTGRES_USER`, `POSTGRES_PASSWORD` - DB connection settings used by API/worker
- `REDIS_HOST_PORT` - Redis port exposed on host
- `WORKER_METRICS_HOST_PORT` - worker metrics host port (maps to container `8081`)
- `VITE_API_PORT` - API port used by frontend build (defaults to `API_HOST_PORT`)
- `VITE_API_URL` - optional full API URL override for frontend build

## API

- `POST /events/batch`

Request:

```json
{
  "userId": "demo-user",
  "clicks": 25
}
```

- `GET /state/{userId}`

Response includes:
- committed counters from Postgres
- pending deltas from Redis
- total values (committed + pending)

## Why this pattern matters

- Redis handles very high increment QPS cheaply.
- Postgres receives fewer, larger writes.
- The demo makes eventual consistency visible: pending vs committed counters.

## Load test with k6

If you have k6 locally:

```bash
k6 run ops/k6/batch_events.js
```

Or with Docker:

```bash
docker run --rm -i --network host -v "$PWD:/work" grafana/k6 run /work/ops/k6/batch_events.js
```

Optional tuning variables:

- `API_BASE` (default `http://localhost:8080`)
- `USER_POOL` (default `2000`)
- `MAX_CLICKS` (default `25`)

Example:

```bash
API_BASE=http://localhost:8080 USER_POOL=5000 MAX_CLICKS=40 k6 run ops/k6/batch_events.js
```

## Metrics overview

`GET /metrics` on API returns:
- received batch count
- total clicks accepted by API
- batch validation/store errors
- state read count

`GET /metrics` on Worker returns:
- flush run count
- flush errors
- total users flushed to Postgres
- average flush duration in milliseconds

## Failure notes

- If Redis fails before flush, uncommitted deltas may be lost.
- This setup enables Redis AOF and snapshotting (`--appendonly yes`) to reduce loss risk.
- Production systems usually add idempotency keys, retries, and monitoring around flush cycles.
