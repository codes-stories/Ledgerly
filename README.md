# Ledgerly

Ledgerly is a trial-scope business banking and financial operations platform.

## Stack
- Go + Chi
- PostgreSQL 16 + pgx
- Next.js + TypeScript (frontend scaffold)
- Docker Compose
- golang-migrate

## Prerequisites
- Docker Desktop / Docker Engine with Compose
- Go 1.24+ (for local development)
- Node.js 20+ (for the frontend)

## Configure
```bash
cp .env.example .env
```

Replace `your-github-username` in `go.mod` and Go imports with your GitHub username before publishing. If you do, run `go mod tidy`.

## Start backend and database
```bash
docker compose up --build
```

Compose starts PostgreSQL, waits for its health check, applies migrations, then starts the API.

Check:
```bash
curl http://localhost:8080/healthz
curl http://localhost:8080/readyz
```

Expected responses: `ok` and `ready`.

Stop:
```bash
docker compose down
```

Remove local database data (destructive):
```bash
docker compose down -v
```

## Run API locally (optional)
Start only PostgreSQL and migrations:
```bash
docker compose up -d postgres
docker compose run --rm migrate
```
Then:
```bash
go mod tidy
go run ./cmd/api
```
Use the host `DATABASE_URL` from `.env.example` (`localhost:5432`).

## Frontend scaffold
```bash
npx create-next-app@latest frontend --typescript --eslint --app --src-dir --use-npm
cd frontend
npm run dev
```
Open http://localhost:3000.

## Phase 1 scope
- PostgreSQL schema for users, businesses, memberships, accounts and ledger accounts.
- Go configuration and PostgreSQL connection pool.
- Health and readiness endpoints.
- No real banking, card issuing, authentication or payment processing is enabled yet.

## Security
The credentials in `docker-compose.yml` are local development-only credentials. Never reuse them in production. Do not commit `.env` or sandbox secrets.
