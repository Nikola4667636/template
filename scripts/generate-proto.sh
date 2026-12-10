#!/bin/sh
set -eu
plugin_dir=$(mktemp -d)
trap 'rm -rf "$plugin_dir"' EXIT

go build -o "$plugin_dir/protoc-gen-go" google.golang.org/protobuf/cmd/protoc-gen-go
go build -o "$plugin_dir/protoc-gen-go-grpc" google.golang.org/grpc/cmd/protoc-gen-go-grpc
protoc -I contracts/proto \
  --plugin="protoc-gen-go=$plugin_dir/protoc-gen-go" \
  --plugin="protoc-gen-go-grpc=$plugin_dir/protoc-gen-go-grpc" \
  --go_out=internal/generated --go_opt=paths=source_relative \
  --go_opt=Mpush/v1/push.proto=github.com/Nikola4667636/template/internal/generated/push/v1 \
  --go-grpc_out=internal/generated --go-grpc_opt=paths=source_relative \
  --go-grpc_opt=Mpush/v1/push.proto=github.com/Nikola4667636/template/internal/generated/push/v1 \
  contracts/proto/trip/v1/trip_service.proto contracts/proto/push/v1/push.proto
