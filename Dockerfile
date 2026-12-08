# Quick Notes module image. Build from the repository root: docker build -t togavsu-quick-notes .
FROM golang:1.22 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/quick-notes ./cmd/quick-notes

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/quick-notes /quick-notes
EXPOSE 8080
ENTRYPOINT ["/quick-notes", "serve"]
