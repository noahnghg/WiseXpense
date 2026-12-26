# The whole private app in one image: the Go server plus the exported web app.
FROM node:22-alpine AS web
WORKDIR /app
COPY client/package.json client/package-lock.json ./
RUN npm ci
COPY client/ ./
ENV NEXT_TELEMETRY_DISABLED=1
RUN npm run build

FROM golang:1.26-alpine AS server
WORKDIR /src
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/... && mkdir /data

# No shell, no package manager, not root.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=server /out/ /usr/local/bin/
COPY --from=web /app/out /srv/web
COPY --from=server --chown=nonroot:nonroot /data /data
ENV WISEXPENSE_DB=/data/wisexpense.db WISEXPENSE_WEB_DIR=/srv/web WISEXPENSE_WEB_ADDR=:3000
EXPOSE 3000
ENTRYPOINT ["/usr/local/bin/wisexpense-server"]
