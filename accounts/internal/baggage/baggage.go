// Package baggage puts the baggage header of a request into its context, so
// the store can choose the database of the request.
package baggage

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

// Header is the name of the header, in HTTP and in gRPC metadata.
const Header = "baggage"

// divertMember is the member of the baggage header that has the divert key,
// such as "baggage: okteto-divert=cindy".
const divertMember = "okteto-divert"

type contextKey struct{}

// NewContext returns a context that carries the value of the baggage header.
func NewContext(ctx context.Context, value string) context.Context {
	if value == "" {
		return ctx
	}
	return context.WithValue(ctx, contextKey{}, value)
}

// DivertKey returns the divert key that ctx carries, or an empty string when
// it carries none.
func DivertKey(ctx context.Context) string {
	header, _ := ctx.Value(contextKey{}).(string)
	for _, member := range strings.Split(header, ",") {
		// A member can have properties: "key=value;property".
		member, _, _ = strings.Cut(member, ";")
		name, value, _ := strings.Cut(member, "=")
		if strings.TrimSpace(name) != divertMember {
			continue
		}
		if key, err := url.PathUnescape(strings.TrimSpace(value)); err == nil && key != "" {
			return key
		}
	}
	return ""
}

// Middleware puts the baggage header of every request into its context.
func Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A request can carry the header more than once: its value is a list.
		value := strings.Join(r.Header.Values(Header), ",")
		next.ServeHTTP(w, r.WithContext(NewContext(r.Context(), value)))
	})
}

// UnaryServerInterceptor puts the baggage header of every gRPC call into its
// context.
func UnaryServerInterceptor(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	return handler(NewContext(ctx, strings.Join(md.Get(Header), ",")), req)
}
