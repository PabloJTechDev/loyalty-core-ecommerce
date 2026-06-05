FROM golang:1.26-alpine AS build
WORKDIR /app
COPY go.mod go.sum* ./
RUN go mod download || true
COPY . .
RUN go build -o /bin/core-ecommerce .

FROM alpine:3.22
COPY --from=build /bin/core-ecommerce /bin/core-ecommerce
EXPOSE 3006
CMD ["/bin/core-ecommerce"]
