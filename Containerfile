# Build stage
FROM golang:1.25-bookworm AS build
WORKDIR /src

RUN go install google.golang.org/protobuf/cmd/protoc-gen-go@latest && \
    go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@latest
RUN apt-get update && apt-get install -y --no-install-recommends protobuf-compiler libprotobuf-dev && rm -rf /var/lib/apt/lists/*

COPY . .

ENV PATH="$PATH:/root/go/bin"

# Copy sibling source trees for replace directives.
RUN mkdir -p /src-siblings && \
    cp -r /src/../tsx-tracker /src-siblings/tsx-tracker 2>/dev/null || true && \
    cp -r /src/../tsx-evaluator /src-siblings/tsx-evaluator 2>/dev/null || true

RUN mkdir -p gen
RUN protoc \
      --go_out=gen --go_opt=paths=source_relative \
      --go-grpc_out=gen --go-grpc_opt=paths=source_relative,require_unimplemented_servers=false \
      -I /usr/include -I proto proto/tsx/v1/history.proto

RUN go mod tidy
RUN CGO_ENABLED=0 go build -o /out/tsx-history ./cmd/server

# Runtime stage
FROM gcr.io/distroless/static-debian12
COPY --from=build /out/tsx-history /tsx-history
EXPOSE 50053
ENTRYPOINT ["/tsx-history"]
