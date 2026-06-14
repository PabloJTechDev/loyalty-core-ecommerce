# loyalty-core-ecommerce

Core del dominio ecommerce de la loyalty platform.

## Propósito
Modelar capacidades de ecommerce/redemption:
- catálogo
- pricing/quote
- reservas
- lifecycle de órdenes

## Estado
Servicio Go con persistencia real en Postgres para catálogo, quotes seed, reservas seed y órdenes seed.

## Endpoints
- `GET /health`
- `GET /metrics`
- `GET /v1/catalog/products`
- `GET /v1/cart/quotes`
- `GET /v1/reservations`
- `GET /v1/orders`

## Persistencia
Este core usa Postgres como storage real.
Por ahora mantiene contratos de lectura y seeds persistidos en tablas propias de ecommerce:
- `ecommerce_catalog_products`
- `ecommerce_cart_quotes`
- `ecommerce_reservation_snapshots`
- `ecommerce_order_snapshots`

## Environment
```bash
cp .env.example .env
```

Variables principales:
- `PORT=3006`
- `APP_ENV=development`
- `DATABASE_URL=postgresql://loyalty_app:loyalty_app_dev_2026@127.0.0.1:5432/loyalty_platform`

## Architecture

Clean Architecture with Go journey packages under `internal/`:

```
internal/
  shared/          → WriteJSON, DecodeJSONBody, LogEvent, Prometheus metrics
  catalog/         → types, usecase, handler, postgres  (GET /v1/catalog/products)
  cart/            → types, usecase, handler, postgres  (GET|POST /v1/cart/quotes)
  checkout/        → types, usecase, handler, postgres  (reservations lifecycle)
  orders/          → types, usecase, handler, postgres  (GET|POST /v1/orders)
  pointsclient/    → HTTP client — notifies core-points on order placed
main.go            → DB init, seed data, route wiring, graceful shutdown
```

Each journey package follows the same layering:

| File | Responsibility |
|---|---|
| `types.go` | Domain entity types + repository interface |
| `usecase.go` | Business logic (calls the repository interface) |
| `handler.go` | HTTP handler (calls use cases, writes JSON) |
| `postgres.go` | Postgres implementation of the repository interface |

Dependency injection is done by constructor functions in `main.go` — no framework.

## Notas técnicas
- Implementación Go stdlib + Prometheus + pgx/pgxpool
- Usa la misma instancia Postgres actual, pero con ownership separado en tablas de ecommerce
- Deja lista la base para mover después reserve / confirm / cancel / place-order al core
