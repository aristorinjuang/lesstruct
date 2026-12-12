package modgen_test

import (
	"testing"

	modgen "github.com/aristorinjuang/lesstruct/modules/modgen/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const goldenHostedPolicyText = `Hosted policy for generated modules (enforced on top of the default gate).

Refused imports in every Go file: C, crypto/tls, flag, go, go/*, io/ioutil, log/syslog, os, os/*, reflect, runtime, runtime/*.

Refused imports outside test scope (_test.go files and testutil/): testing, testing/*, github.com/davecgh/go-spew, github.com/davecgh/go-spew/..., github.com/go-chi/chi/v5/middleware, github.com/pmezard/go-difflib, github.com/pmezard/go-difflib/..., github.com/stretchr/objx, github.com/stretchr/objx/..., github.com/stretchr/testify, github.com/stretchr/testify/..., gopkg.in/yaml.v3, gopkg.in/yaml.v3/....

Refused calls in non-test files (_test.go files only are exempt): archive/zip.OpenReader, database/sql.Open, database/sql.OpenDB, github.com/go-chi/chi/v5/middleware.Profiler, html/template.ParseFiles, html/template.ParseGlob, net/http.Client, net/http.DefaultClient, net/http.DefaultServeMux, net/http.DefaultTransport, net/http.Dir, net/http.FileServer, net/http.FileServerFS, net/http.Get, net/http.Handle, net/http.HandleFunc, net/http.Head, net/http.ListenAndServe, net/http.ListenAndServeTLS, net/http.NewRequest, net/http.NewRequestWithContext, net/http.Post, net/http.PostForm, net/http.ProxyFromEnvironment, net/http.Serve, net/http.ServeFile, net/http.ServeFileFS, net/http.ServeTLS, net/http.Server, net/http.Transport, path/filepath.EvalSymlinks, path/filepath.Glob, path/filepath.Walk, path/filepath.WalkDir, text/template.ParseFiles, text/template.ParseGlob.

The template methods ParseFiles and ParseGlob are refused on any receiver, and dot imports of watched packages are refused. Files that do not parse fail closed.`

func TestHostedPolicyTextGolden(t *testing.T) {
	assert.Equal(t, goldenHostedPolicyText, modgen.HostedPolicyText())
}

func TestHostedPolicyTextCoversLists(t *testing.T) {
	tests := []struct {
		name    string
		substr  string
		wantErr bool
	}{
		{
			name:    "everywhere - os",
			substr:  " os, ",
			wantErr: false,
		},
		{
			name:    "everywhere - os subtree",
			substr:  "os/*",
			wantErr: false,
		},
		{
			name:    "everywhere - go subtree",
			substr:  "go/*",
			wantErr: false,
		},
		{
			name:    "everywhere - cgo",
			substr:  " C, ",
			wantErr: false,
		},
		{
			name:    "non-test - testing family",
			substr:  "testing, testing/*",
			wantErr: false,
		},
		{
			name:    "non-test - chi middleware",
			substr:  "github.com/go-chi/chi/v5/middleware,",
			wantErr: false,
		},
		{
			name:    "non-test - testify tree",
			substr:  "github.com/stretchr/testify/...",
			wantErr: false,
		},
		{
			name:    "non-test - yaml tree",
			substr:  "gopkg.in/yaml.v3/...",
			wantErr: false,
		},
		{
			name:    "calls - http get",
			substr:  "net/http.Get,",
			wantErr: false,
		},
		{
			name:    "calls - sql open",
			substr:  "database/sql.Open,",
			wantErr: false,
		},
		{
			name:    "calls - mux handle",
			substr:  "net/http.Handle,",
			wantErr: false,
		},
		{
			name:    "calls - serve mux",
			substr:  "net/http.DefaultServeMux,",
			wantErr: false,
		},
		{
			name:    "calls - chi profiler",
			substr:  "middleware.Profiler",
			wantErr: false,
		},
		{
			name:    "calls - zip open reader",
			substr:  "archive/zip.OpenReader",
			wantErr: false,
		},
		{
			name:    "calls - template parse",
			substr:  "html/template.ParseFiles",
			wantErr: false,
		},
		{
			name:    "methods fallback",
			substr:  "ParseFiles and ParseGlob are refused on any receiver",
			wantErr: false,
		},
		{
			name:    "dot imports",
			substr:  "dot imports of watched packages are refused",
			wantErr: false,
		},
		{
			name:    "fail closed",
			substr:  "Files that do not parse fail closed",
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.wantErr, false)
			assert.Contains(t, modgen.HostedPolicyText(), tt.substr)
		})
	}
}
