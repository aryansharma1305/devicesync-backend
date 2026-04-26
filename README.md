# DeviceSync

AI-powered hardware compatibility platform.

## Status

![CI](https://github.com/aryansharma1305/devicesync-backend/actions/workflows/ci.yml/badge.svg)

## Stack

- Go 1.22+ + Gin (API gateway)
- PostgreSQL 16 (primary store)
- Redis 7 (compatibility cache)
- Python 3.11 + FastAPI + XGBoost (ML service)
- Go agent (cross-platform hardware scanner)

## Local Setup (macOS)

```bash
brew install postgresql@16 redis golang-migrate
brew services start postgresql@16
brew services start redis
go mod tidy
make migrate
make dev
```

## Run ML Service

```bash
cd ml && source venv/bin/activate
uvicorn main:app --host 0.0.0.0 --port 8001
```

## Run Agent

```bash
cd agent && ./devicesync-agent
```
