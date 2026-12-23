# Build an embedded, standalone Linux executable; the controller runs on
# the host. The final stage is an artifact, not an execution-server image.
FROM node:24.24.0-bookworm-slim AS frontend
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

FROM golang:1.27.5-bookworm AS backend
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
COPY migrations/ migrations/
COPY web/*.go web/
COPY --from=frontend /src/web/dist web/dist
RUN CGO_ENABLED=0 go build -tags webui -buildvcs=false -trimpath -o /out/zet ./cmd/zet

FROM scratch AS artifact
COPY --from=backend /out/zet /zet
ENTRYPOINT ["/zet"]
