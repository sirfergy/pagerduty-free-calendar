# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build

ARG TARGETARCH
WORKDIR /src
COPY go.mod ./
COPY *.go ./
RUN CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/calendar-relay .

FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=build /out/calendar-relay /calendar-relay
EXPOSE 8080
ENTRYPOINT ["/calendar-relay"]
