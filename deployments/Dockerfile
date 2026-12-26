# The server with the web app inside. The collector is a native program and is not here.
FROM node:24-alpine AS web
WORKDIR /src/apps/web
COPY apps/web/package.json apps/web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY api /src/api
COPY apps/web ./
RUN npm run build

FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/apps/web/dist ./internal/webui/dist
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X missioncontrol/internal/version.Version=$VERSION" -o /amc-server ./cmd/server && mkdir /data

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /amc-server /amc-server
# A new volume takes the owner of this folder.
COPY --from=build --chown=65532:65532 --chmod=700 /data /data
USER 65532:65532
EXPOSE 7410
HEALTHCHECK --interval=10s --timeout=4s --start-period=20s CMD ["/amc-server", "healthcheck"]
ENTRYPOINT ["/amc-server"]
