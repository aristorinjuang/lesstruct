package client_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aristorinjuang/lesstruct/pkg/apiv1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClient_PostTypeSlugEscaped(t *testing.T) {
	tests := []struct {
		name       string
		run        func(c *client.Client) error
		wantMethod string
		wantPath   string
	}{
		{
			name: "success - list reads the post types collection",
			run: func(c *client.Client) error {
				_, _, err := c.ListPostTypes(context.Background())
				return err
			},
			wantMethod: http.MethodGet,
			wantPath:   "/api/v1/post_types",
		},
		{
			name: "success - update escapes the slug path segment",
			run: func(c *client.Client) error {
				_, _, err := c.UpdatePostType(context.Background(), "a/b c", client.PostTypeRequest{
					Name:     "Recipe",
					Slug:     "a/b c",
					Supports: []string{"title"},
				})
				return err
			},
			wantMethod: http.MethodPut,
			wantPath:   "/api/v1/post_types/a%2Fb%20c",
		},
		{
			name: "success - delete escapes the slug path segment",
			run: func(c *client.Client) error {
				_, _, err := c.DeletePostType(context.Background(), "a/b c")
				return err
			},
			wantMethod: http.MethodDelete,
			wantPath:   "/api/v1/post_types/a%2Fb%20c",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotMethod, gotPath string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotMethod = r.Method
				gotPath = r.URL.EscapedPath()
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":{"slug":"recipe"}}`))
			}))
			defer srv.Close()

			c, err := client.New(srv.URL, "k")
			require.NoError(t, err)
			require.NoError(t, tt.run(c))
			assert.Equal(t, tt.wantMethod, gotMethod)
			assert.Equal(t, tt.wantPath, gotPath)
		})
	}
}
