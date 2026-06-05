# loyalty-core-ecommerce

Core del dominio ecommerce de la loyalty platform.

## Propósito
Modelar capacidades de ecommerce/redemption:
- catálogo
- pricing/quote
- reservas
- lifecycle de órdenes

## Estado
Bootstrap funcional con contratos mock mínimos para catálogo, quotes, reservas y órdenes.

## Endpoints
- `GET /health`
- `GET /metrics`
- `GET /v1/catalog/products`
- `GET /v1/cart/quotes`
- `GET /v1/reservations`
- `GET /v1/orders`

## Notas técnicas
- Implementación Go stdlib + Prometheus
- Sin persistencia todavía; usa memoria/mock para bootstrap
- Pensado para evolucionar luego hacia pricing, reservas y órdenes con persistencia real
