// Package baggage propagates the baggage header from the request or the
// message that a service receives to the requests and the messages that it
// sends while handling it.
//
// Okteto Divert routes a request by its baggage header, such as
// "baggage: okteto-divert=cindy". A service that doesn't forward it breaks the
// chain: its calls reach the Shared Namespace, whatever the header said.
package baggage

import (
	"context"
	"net/http"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

// Header is the name of the header, in HTTP, in gRPC metadata and in the
// headers of a message.
const Header = "baggage"

type contextKey struct{}

// NewContext returns a context that carries the value of the baggage header.
func NewContext(ctx context.Context, value string) context.Context {
	if value == "" {
		return ctx
	}
	return context.WithValue(ctx, contextKey{}, value)
}

// FromContext returns the value of the baggage header that ctx carries, or an
// empty string when it carries none.
func FromContext(ctx context.Context) string {
	value, _ := ctx.Value(contextKey{}).(string)
	return value
}

// Middleware puts the baggage header of every request into its context.
func Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A request can carry the header more than once: its value is a list.
		value := strings.Join(r.Header.Values(Header), ",")
		next.ServeHTTP(w, r.WithContext(NewContext(r.Context(), value)))
	})
}

// UnaryClientInterceptor forwards the baggage header of the context on every
// gRPC call.
func UnaryClientInterceptor() grpc.UnaryClientInterceptor {
	return func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		if value := FromContext(ctx); value != "" {
			ctx = metadata.AppendToOutgoingContext(ctx, Header, value)
		}
		return invoker(ctx, method, req, reply, cc, opts...)
	}
}
