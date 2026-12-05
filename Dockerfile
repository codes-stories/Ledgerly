FROM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /out/ledgerly-api ./cmd/api
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/ledgerly-api /ledgerly-api
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/ledgerly-api"]
