# The image carries the service binary, not a second implementation: the same
# backend/cmd/server that scripts/backend-smoke.sh drives locally. Built by
# scripts/backend-cloud.sh into dist/ with the pinned toolchain, static.
FROM alpine:3.21
WORKDIR /app
COPY dist/pgd1-api /app/pgd1-api
COPY dist/migrations /migrations
EXPOSE 8080
ENTRYPOINT ["/app/pgd1-api"]
