# Builds a small image that serves one illion.
#   docker build -t brazillion .
#   docker run -p 8080:8080 -v illion-data:/data brazillion
# Serve a different illion with -e ILLION_DIR=/illions/<name>.

FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/illion ./cmd/illion

FROM alpine:3.22
RUN adduser -D -H app && mkdir /data && chown app /data
COPY --from=build /out/illion /usr/local/bin/illion
COPY illions /illions
USER app
ENV ILLION_DIR=/illions/brazillion
EXPOSE 8080
VOLUME /data
CMD ["illion", "serve", "--db", "/data/illion.db"]
