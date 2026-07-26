# Garami protocol bindings

This directory vendors the canonical Garami repository protocol schema and its generated Go
bindings. The source schema comes from:

- repository: <https://github.com/garami-vcs/garami>
- commit: `5246f7e7a6541cb441b468eddcbe29331bc0f169`
- schema SHA-256: `f712f66af2560ecb55a341c74d091c3fdbaa9d4d9016ded7c5b97515043b4865`
- descriptor SHA-256: `b02669125008924757c7176895ac63a9b0b5a30d7702ed7888a1bb6b770fec05`
- semantic corpus SHA-256: `1477f5ebfc0129e9830c3b19f9761ae59ede27b38d48bf98a30456378f9b4910`

The schema remains byte-for-byte identical at the Garami protocol 1.1 selective-fetch checkpoint.
Do not edit the vendored copy, descriptor, semantic specification, or fixture independently.
Update them from Garami, update all pinned digests, regenerate both Go files and the descriptor,
and run the protocol and object package tests.

Generation requires `protoc` 35.1, `protoc-gen-go` 1.36.11, and
`protoc-gen-go-grpc` 1.5.1:

```sh
PATH="/path/to/pinned/protobuf/plugins:$PATH" go generate ./garamiprotos
go test ./garamiprotos
```

`schema_test.go` pins the schema, descriptor, and generated outputs so CI detects a schema-only or
generated-only update. The Go verifier test independently pins and runs Garami's complete
`semantic-hash-v1.json` corpus.

The `garami-proto` workflow regenerates the checked-in artifacts and requires a clean diff. Buf
also lints the module and applies `FILE` compatibility rules against the `master` version after the
first version of this module lands.
