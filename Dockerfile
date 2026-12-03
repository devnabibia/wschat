# Build a small, self-contained Go server image.
FROM golang:1.22-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/wschat .

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /
COPY --from=build /out/wschat /wschat
ENV PORT=8080
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/wschat"]
