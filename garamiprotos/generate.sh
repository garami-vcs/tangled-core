#!/bin/sh
set -eu

schema=garami/v1/repository.proto
go_import='tangled.org/core/garamiprotos/gen/garami/v1;garamiv1'

protoc \
  -I . \
  --include_imports \
  --descriptor_set_out=garami/v1/repository.descriptor.pb \
  --go_out=.. \
  --go_opt=module=tangled.org/core \
  --go_opt="M${schema}=${go_import}" \
  --go-grpc_out=.. \
  --go-grpc_opt=module=tangled.org/core \
  --go-grpc_opt="M${schema}=${go_import}" \
  "$schema"
