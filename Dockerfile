FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /out/api-gateway .

FROM alpine:3.25
WORKDIR /app
COPY --from=build /out/api-gateway /usr/local/bin/api-gateway
COPY config.yaml ./config.yaml
ENTRYPOINT ["api-gateway"]
