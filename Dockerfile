FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd cmd
COPY internal internal
ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /gozzle ./cmd/gozzle

FROM scratch
COPY --from=build /gozzle /gozzle

ENV GOZZLE_LISTEN=0.0.0.0:9090
EXPOSE 9090
ENTRYPOINT ["/gozzle"]
