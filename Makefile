# Regenerates the gRPC code of both subsystems from accounts/proto.
# Requires buf, protoc-gen-go and protoc-gen-go-grpc in your PATH.
.PHONY: proto
proto:
	buf generate
