# Build context: the repo root (compose.yaml sets it).
FROM golang:1.27.4-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /demosources ./tools/demosources

FROM gcr.io/distroless/static-debian12
COPY --from=build /demosources /demosources
ENTRYPOINT ["/demosources"]
