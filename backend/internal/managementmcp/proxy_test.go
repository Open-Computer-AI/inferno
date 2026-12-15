package managementmcp

import (
	"context"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// A real listener populates http.LocalAddrContextKey, unlike a recorder.
func TestMCPBehindLoopbackProxy(t *testing.T) {
	router, _ := newTestEndpoint(http.NotFoundHandler())
	server := httptest.NewServer(router)
	defer server.Close()
	for _, tc := range []struct {
		name, host, origin, token string
		status                    int
	}{
		{"configured public host", "platform.example", "", "reader", 200},
		{"wrong host", "other.example", "", "reader", 403},
		{"different port", "platform.example:444", "", "reader", 403},
		{"wrong origin", "platform.example", "https://unknown.example", "reader", 403},
		{"missing credentials", "platform.example", "", "", 401},
		{"direct local client", server.Listener.Addr().String(), "", "reader", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequest("POST", server.URL+"/api/v1/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`))
			require.NoError(t, err)
			req.Host = tc.host
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			req.Header.Set("MCP-Protocol-Version", "2025-06-18")
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}
			res, err := server.Client().Do(req)
			require.NoError(t, err)
			defer res.Body.Close()
			body, err := io.ReadAll(res.Body)
			require.NoError(t, err)
			require.Equal(t, tc.status, res.StatusCode, string(body))
			if tc.status == 200 {
				require.Contains(t, string(body), "user_list_channels")
				require.NotContains(t, string(body), "user_create_api_key")
				require.NotContains(t, string(body), "admin_get_dashboard")
			}
		})
	}
}

func TestLocalTransportRequiresAuthenticatedNativeLoopback(t *testing.T) {
	base := httptest.NewRequest(http.MethodPost, "https://platform.example/api/v1/mcp", nil)
	base.RemoteAddr = "127.0.0.1:5151"
	addr := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8080}
	base = base.WithContext(context.WithValue(base.Context(), http.LocalAddrContextKey, addr))
	require.Same(t, base, localTransportRequest(base))
	id := &authenticatedRequest{principal: &service.MCPPrincipal{Resource: "https://platform.example/api/v1/mcp"}, request: base}
	req := base.WithContext(context.WithValue(base.Context(), requestKey{}, id))
	require.Equal(t, addr.String(), localTransportRequest(req).Host)
	require.Equal(t, "platform.example", req.Host)
	req.RemoteAddr = "192.0.2.3:1234"
	req.Header.Set("X-Forwarded-For", "127.0.0.1")
	require.Same(t, req, localTransportRequest(req))
	req.RemoteAddr = "127.0.0.1:5151"
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	require.Same(t, req, localTransportRequest(req))
	req.Header.Del("Sec-Fetch-Site")
	req.Header.Set("Origin", "https://platform.example")
	require.Same(t, req, localTransportRequest(req))
}
