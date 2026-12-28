# Stage 1: Build React + Vite Frontend
FROM node:22-alpine AS web-builder
WORKDIR /src/frontend
COPY frontend/package*.json ./
RUN npm ci
COPY frontend/ ./
RUN npm run build

# Stage 2: Build CGO-Free Go API Server with Embedded SQLite Driver (modernc.org/sqlite)
FROM golang:1.26-alpine AS api-builder
WORKDIR /src/backend
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /out/stratos-api .

# Stage 3: Minimal Non-Root Runtime Image
FROM alpine:3.21
RUN apk add --no-cache ca-certificates wget && adduser -D -u 1000 cloud
WORKDIR /app
COPY --from=api-builder /out/stratos-api /app/stratos-api
COPY --from=web-builder /src/frontend/dist /app/static
COPY db/schema.sql /app/db/schema.sql
RUN mkdir -p /app/data && chown -R cloud:cloud /app
USER cloud

ENV PORT=8080 \
    STATIC_DIR=/app/static \
    DB_DRIVER=sqlite \
    DATABASE_URL=/app/data/platform.db

EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8080/api/v1/health || exit 1

CMD ["/app/stratos-api"]
