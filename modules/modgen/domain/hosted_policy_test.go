package modgen_test

import (
	"context"
	"maps"
	"strings"
	"testing"

	modgen "github.com/aristorinjuang/lesstruct/modules/modgen/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func hostedProbeProject(extra map[string]string) modgen.Project {
	files := maps.Clone(validReportProject().Files)
	maps.Copy(files, extra)
	return modgen.NewProject(
		"forum",
		nil,
		files,
		"",
	)
}

func TestHostedPolicyValidator(t *testing.T) {
	tests := []struct {
		name      string
		project   modgen.Project
		inner     modgen.ProjectValidator
		wantValid bool
		wantRules []string
		wantErr   bool
	}{
		{
			name:      "success - default-valid project passes hosted gate",
			project:   hostedProbeProject(nil),
			inner:     nil,
			wantValid: true,
			wantRules: nil,
			wantErr:   false,
		},
		{
			name: "success - http handler idiom allowed",
			project: hostedProbeProject(map[string]string{
				"api/ok.go": "package api\n\nimport (\n\t\"net/http\"\n\t\"github.com/aristorinjuang/lesstruct/kernel/httpx\"\n)\n\nfunc x(w http.ResponseWriter, r *http.Request) {\n\t_ = httpx.Success\n\t_ = http.MethodGet\n\t_ = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})\n}\n",
			}),
			inner:     nil,
			wantValid: true,
			wantRules: nil,
			wantErr:   false,
		},
		{
			name: "success - store keeps the WithDB handle",
			project: hostedProbeProject(map[string]string{
				"store/store.go": "package store\n\nimport (\n\t\"database/sql\"\n)\n\nfunc x(db *sql.DB) {\n\t_ = db\n}\n",
			}),
			inner:     nil,
			wantValid: true,
			wantRules: nil,
			wantErr:   false,
		},
		{
			name: "success - testing in test file",
			project: hostedProbeProject(map[string]string{
				"api/handler_test.go": "package api_test\n\nimport (\n\t\"testing\"\n)\n\nfunc y(t *testing.T) {\n\t_ = t\n}\n",
			}),
			inner:     nil,
			wantValid: true,
			wantRules: nil,
			wantErr:   false,
		},
		{
			name: "success - testing under testutil",
			project: hostedProbeProject(map[string]string{
				"testutil/helper.go": "package testutil\n\nimport (\n\t\"testing\"\n)\n\nfunc y(t *testing.T) {\n\t_ = t\n}\n",
			}),
			inner:     nil,
			wantValid: true,
			wantRules: nil,
			wantErr:   false,
		},
		{
			name: "error - os import",
			project: hostedProbeProject(map[string]string{
				"store/os.go": "package store\n\nimport (\n\t\"os\"\n)\n\nvar _ = os.Getenv\n",
			}),
			inner:     nil,
			wantValid: false,
			wantRules: []string{"module-hosted-import"},
			wantErr:   false,
		},
		{
			name: "error - os exec import hits both gates",
			project: hostedProbeProject(map[string]string{
				"store/exec.go": "package store\n\nimport (\n\t\"os/exec\"\n)\n\nvar _ = exec.Command\n",
			}),
			inner:     nil,
			wantValid: false,
			wantRules: []string{"module-go-exec", "module-hosted-import"},
			wantErr:   false,
		},
		{
			name: "error - io ioutil import",
			project: hostedProbeProject(map[string]string{
				"store/ioutil.go": "package store\n\nimport (\n\t\"io/ioutil\"\n)\n\nvar _ = ioutil.Discard\n",
			}),
			inner:     nil,
			wantValid: false,
			wantRules: []string{"module-hosted-import"},
			wantErr:   false,
		},
		{
			name: "error - crypto tls import",
			project: hostedProbeProject(map[string]string{
				"store/tls.go": "package store\n\nimport (\n\t\"crypto/tls\"\n)\n\nvar _ = tls.Config{}\n",
			}),
			inner:     nil,
			wantValid: false,
			wantRules: []string{"module-hosted-import"},
			wantErr:   false,
		},
		{
			name: "error - log syslog import",
			project: hostedProbeProject(map[string]string{
				"store/syslog.go": "package store\n\nimport (\n\t\"log/syslog\"\n)\n\nvar _ = syslog.LOG_INFO\n",
			}),
			inner:     nil,
			wantValid: false,
			wantRules: []string{"module-hosted-import"},
			wantErr:   false,
		},
		{
			name: "error - go build import",
			project: hostedProbeProject(map[string]string{
				"store/gobuild.go": "package store\n\nimport (\n\t\"go/build\"\n)\n\nvar _ = build.Default\n",
			}),
			inner:     nil,
			wantValid: false,
			wantRules: []string{"module-hosted-import"},
			wantErr:   false,
		},
		{
			name: "error - reflect import",
			project: hostedProbeProject(map[string]string{
				"store/reflect.go": "package store\n\nimport (\n\t\"reflect\"\n)\n\nvar _ = reflect.TypeOf\n",
			}),
			inner:     nil,
			wantValid: false,
			wantRules: []string{"module-hosted-import"},
			wantErr:   false,
		},
		{
			name: "error - runtime subpackage import",
			project: hostedProbeProject(map[string]string{
				"store/metrics.go": "package store\n\nimport (\n\t\"runtime/metrics\"\n)\n\nvar _ = metrics.All\n",
			}),
			inner:     nil,
			wantValid: false,
			wantRules: []string{"module-hosted-import"},
			wantErr:   false,
		},
		{
			name: "error - flag import",
			project: hostedProbeProject(map[string]string{
				"store/flag.go": "package store\n\nimport (\n\t\"flag\"\n)\n\nvar _ = flag.CommandLine\n",
			}),
			inner:     nil,
			wantValid: false,
			wantRules: []string{"module-hosted-import"},
			wantErr:   false,
		},
		{
			name: "error - testing import outside test scope",
			project: hostedProbeProject(map[string]string{
				"store/testing.go": "package store\n\nimport (\n\t\"testing\"\n)\n\nvar _ = testing.T{}\n",
			}),
			inner:     nil,
			wantValid: false,
			wantRules: []string{"module-hosted-import"},
			wantErr:   false,
		},
		{
			name: "error - aliased os import",
			project: hostedProbeProject(map[string]string{
				"store/alias.go": "package store\n\nimport (\n\tmyos \"os\"\n)\n\nvar _ = myos.Getenv\n",
			}),
			inner:     nil,
			wantValid: false,
			wantRules: []string{"module-hosted-import"},
			wantErr:   false,
		},
		{
			name: "error - dot os import",
			project: hostedProbeProject(map[string]string{
				"store/dot.go": "package store\n\nimport (\n\t. \"os\"\n)\n\nvar _ = Getenv\n",
			}),
			inner:     nil,
			wantValid: false,
			wantRules: []string{"module-hosted-import"},
			wantErr:   false,
		},
		{
			name: "error - http get call",
			project: hostedProbeProject(map[string]string{
				"api/get.go": "package api\n\nimport (\n\t\"net/http\"\n\t\"github.com/aristorinjuang/lesstruct/kernel/httpx\"\n)\n\nfunc x() {\n\t_ = httpx.Success\n\t_ = http.Get\n}\n",
			}),
			inner:     nil,
			wantValid: false,
			wantRules: []string{"module-hosted-call"},
			wantErr:   false,
		},
		{
			name: "error - http client type",
			project: hostedProbeProject(map[string]string{
				"api/client.go": "package api\n\nimport (\n\t\"net/http\"\n\t\"github.com/aristorinjuang/lesstruct/kernel/httpx\"\n)\n\nfunc x() {\n\t_ = httpx.Success\n\t_ = http.Client{}\n}\n",
			}),
			inner:     nil,
			wantValid: false,
			wantRules: []string{"module-hosted-call"},
			wantErr:   false,
		},
		{
			name: "error - http default client",
			project: hostedProbeProject(map[string]string{
				"api/defaultclient.go": "package api\n\nimport (\n\t\"net/http\"\n\t\"github.com/aristorinjuang/lesstruct/kernel/httpx\"\n)\n\nfunc x() {\n\t_ = httpx.Success\n\t_ = http.DefaultClient\n}\n",
			}),
			inner:     nil,
			wantValid: false,
			wantRules: []string{"module-hosted-call"},
			wantErr:   false,
		},
		{
			name: "error - http serve file",
			project: hostedProbeProject(map[string]string{
				"api/servefile.go": "package api\n\nimport (\n\t\"net/http\"\n\t\"github.com/aristorinjuang/lesstruct/kernel/httpx\"\n)\n\nfunc x() {\n\t_ = httpx.Success\n\t_ = http.ServeFile\n}\n",
			}),
			inner:     nil,
			wantValid: false,
			wantRules: []string{"module-hosted-call"},
			wantErr:   false,
		},
		{
			name: "error - http listen and serve",
			project: hostedProbeProject(map[string]string{
				"api/listen.go": "package api\n\nimport (\n\t\"net/http\"\n\t\"github.com/aristorinjuang/lesstruct/kernel/httpx\"\n)\n\nfunc x() {\n\t_ = httpx.Success\n\t_ = http.ListenAndServe\n}\n",
			}),
			inner:     nil,
			wantValid: false,
			wantRules: []string{"module-hosted-call"},
			wantErr:   false,
		},
		{
			name: "error - http proxy from environment",
			project: hostedProbeProject(map[string]string{
				"api/proxy.go": "package api\n\nimport (\n\t\"net/http\"\n\t\"github.com/aristorinjuang/lesstruct/kernel/httpx\"\n)\n\nfunc x() {\n\t_ = httpx.Success\n\t_ = http.ProxyFromEnvironment\n}\n",
			}),
			inner:     nil,
			wantValid: false,
			wantRules: []string{"module-hosted-call"},
			wantErr:   false,
		},
		{
			name: "error - chi profiler",
			project: hostedProbeProject(map[string]string{
				"api/profiler.go": "package api\n\nimport (\n\tchimw \"github.com/go-chi/chi/v5/middleware\"\n\t\"github.com/aristorinjuang/lesstruct/kernel/httpx\"\n)\n\nfunc x() {\n\t_ = httpx.Success\n\t_ = chimw.Profiler\n}\n",
			}),
			inner:     nil,
			wantValid: false,
			wantRules: []string{"module-hosted-call"},
			wantErr:   false,
		},
		{
			name: "error - sql open call",
			project: hostedProbeProject(map[string]string{
				"store/open.go": "package store\n\nimport (\n\t\"database/sql\"\n)\n\nvar _ = sql.Open\n",
			}),
			inner:     nil,
			wantValid: false,
			wantRules: []string{"module-hosted-call"},
			wantErr:   false,
		},
		{
			name: "error - template parse files",
			project: hostedProbeProject(map[string]string{
				"store/parsefiles.go": "package store\n\nimport (\n\t\"html/template\"\n)\n\nvar _ = template.ParseFiles\n",
			}),
			inner:     nil,
			wantValid: false,
			wantRules: []string{"module-hosted-call"},
			wantErr:   false,
		},
		{
			name: "error - template parse glob method",
			project: hostedProbeProject(map[string]string{
				"store/parseglob.go": "package store\n\nimport (\n\t\"text/template\"\n)\n\nfunc x() {\n\ttmpl := template.New(\"x\")\n\t_, _ = tmpl.ParseGlob(\"a\")\n}\n",
			}),
			inner:     nil,
			wantValid: false,
			wantRules: []string{"module-hosted-call"},
			wantErr:   false,
		},
		{
			name: "error - bare parse files through dot import",
			project: hostedProbeProject(map[string]string{
				"store/dotparse.go": "package store\n\nimport (\n\t. \"text/template\"\n)\n\nfunc x() {\n\t_, _ = ParseFiles(\"a\")\n}\n",
			}),
			inner:     nil,
			wantValid: false,
			wantRules: []string{"module-hosted-call"},
			wantErr:   false,
		},
		{
			name: "error - filepath walk",
			project: hostedProbeProject(map[string]string{
				"store/walk.go": "package store\n\nimport (\n\t\"path/filepath\"\n)\n\nvar _ = filepath.Walk\n",
			}),
			inner:     nil,
			wantValid: false,
			wantRules: []string{"module-hosted-call"},
			wantErr:   false,
		},
		{
			name: "error - zip open reader",
			project: hostedProbeProject(map[string]string{
				"store/zip.go": "package store\n\nimport (\n\t\"archive/zip\"\n)\n\nvar _ = zip.OpenReader\n",
			}),
			inner:     nil,
			wantValid: false,
			wantRules: []string{"module-hosted-call"},
			wantErr:   false,
		},
		{
			name: "error - http get in store file is blocked",
			project: hostedProbeProject(map[string]string{
				"store/get.go": "package store\n\nimport (\n\t\"net/http\"\n)\n\nvar _ = http.Get\n",
			}),
			inner:     nil,
			wantValid: false,
			wantRules: []string{"module-hosted-call"},
			wantErr:   false,
		},
		{
			name: "error - pinned inner findings preserved",
			project: hostedProbeProject(map[string]string{
				"store/os.go": "package store\n\nimport (\n\t\"os\"\n)\n\nvar _ = os.Getenv\n",
			}),
			inner:     modgen.NewValidatorWithKernelVersion("v9.9.9"),
			wantValid: false,
			wantRules: []string{"module-go-kernel-pin", "module-hosted-import"},
			wantErr:   false,
		},
		{
			name: "error - inner file findings preserved",
			project: modgen.NewProject(
				"forum",
				nil,
				map[string]string{
					"go.mod":      reportGoMod,
					"module.go":   reportModuleGo,
					"store/os.go": "package store\n\nimport (\n\t\"os\"\n)\n\nvar _ = os.Getenv\n",
				},
				"",
			),
			inner:     nil,
			wantValid: false,
			wantRules: []string{"module-files", "module-hosted-import"},
			wantErr:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			report := modgen.NewHostedPolicyValidator(tt.inner).Validate(context.Background(), tt.project)
			require.Equal(t, tt.wantErr, false)
			assert.Equal(t, tt.wantValid, report.Valid)
			for _, rule := range tt.wantRules {
				assert.Contains(t, reportRules(report), rule)
			}
		})
	}
}

func TestHostedPolicyBlockedCallMatrix(t *testing.T) {
	tests := []struct {
		name       string
		importPath string
		selector   string
	}{
		{
			name:       "net/http Get",
			importPath: "net/http",
			selector:   "Get",
		},
		{
			name:       "net/http Post",
			importPath: "net/http",
			selector:   "Post",
		},
		{
			name:       "net/http Head",
			importPath: "net/http",
			selector:   "Head",
		},
		{
			name:       "net/http PostForm",
			importPath: "net/http",
			selector:   "PostForm",
		},
		{
			name:       "net/http NewRequest",
			importPath: "net/http",
			selector:   "NewRequest",
		},
		{
			name:       "net/http NewRequestWithContext",
			importPath: "net/http",
			selector:   "NewRequestWithContext",
		},
		{
			name:       "net/http Client",
			importPath: "net/http",
			selector:   "Client",
		},
		{
			name:       "net/http DefaultClient",
			importPath: "net/http",
			selector:   "DefaultClient",
		},
		{
			name:       "net/http Transport",
			importPath: "net/http",
			selector:   "Transport",
		},
		{
			name:       "net/http DefaultTransport",
			importPath: "net/http",
			selector:   "DefaultTransport",
		},
		{
			name:       "net/http ServeFile",
			importPath: "net/http",
			selector:   "ServeFile",
		},
		{
			name:       "net/http FileServer",
			importPath: "net/http",
			selector:   "FileServer",
		},
		{
			name:       "net/http Dir",
			importPath: "net/http",
			selector:   "Dir",
		},
		{
			name:       "net/http Server",
			importPath: "net/http",
			selector:   "Server",
		},
		{
			name:       "net/http ListenAndServe",
			importPath: "net/http",
			selector:   "ListenAndServe",
		},
		{
			name:       "net/http ListenAndServeTLS",
			importPath: "net/http",
			selector:   "ListenAndServeTLS",
		},
		{
			name:       "net/http Serve",
			importPath: "net/http",
			selector:   "Serve",
		},
		{
			name:       "net/http ServeTLS",
			importPath: "net/http",
			selector:   "ServeTLS",
		},
		{
			name:       "net/http ProxyFromEnvironment",
			importPath: "net/http",
			selector:   "ProxyFromEnvironment",
		},
		{
			name:       "database/sql Open",
			importPath: "database/sql",
			selector:   "Open",
		},
		{
			name:       "database/sql OpenDB",
			importPath: "database/sql",
			selector:   "OpenDB",
		},
		{
			name:       "html/template ParseFiles",
			importPath: "html/template",
			selector:   "ParseFiles",
		},
		{
			name:       "html/template ParseGlob",
			importPath: "html/template",
			selector:   "ParseGlob",
		},
		{
			name:       "text/template ParseFiles",
			importPath: "text/template",
			selector:   "ParseFiles",
		},
		{
			name:       "text/template ParseGlob",
			importPath: "text/template",
			selector:   "ParseGlob",
		},
		{
			name:       "path/filepath Walk",
			importPath: "path/filepath",
			selector:   "Walk",
		},
		{
			name:       "path/filepath WalkDir",
			importPath: "path/filepath",
			selector:   "WalkDir",
		},
		{
			name:       "path/filepath Glob",
			importPath: "path/filepath",
			selector:   "Glob",
		},
		{
			name:       "path/filepath EvalSymlinks",
			importPath: "path/filepath",
			selector:   "EvalSymlinks",
		},
		{
			name:       "archive/zip OpenReader",
			importPath: "archive/zip",
			selector:   "OpenReader",
		},
		{
			name:       "chi middleware Profiler",
			importPath: "github.com/go-chi/chi/v5/middleware",
			selector:   "Profiler",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base := tt.importPath
			if idx := strings.LastIndex(base, "/"); idx >= 0 {
				base = base[idx+1:]
			}
			project := hostedProbeProject(map[string]string{
				"store/probe.go": "package store\n\nimport (\n\t\"" + tt.importPath + "\"\n)\n\nvar _ = " + base + "." + tt.selector + "\n",
			})
			report := modgen.NewHostedPolicyValidator(nil).Validate(context.Background(), project)
			assert.False(t, report.Valid)
			assert.Contains(t, reportRules(report), "module-hosted-call")
		})
	}
}

func TestHostedPolicyBlockedImportMatrix(t *testing.T) {
	tests := []struct {
		name       string
		importPath string
		inTest     bool
		wantValid  bool
		wantRule   string
	}{
		{
			name:       "os",
			importPath: "os",
			inTest:     false,
			wantValid:  false,
			wantRule:   "module-hosted-import",
		},
		{
			name:       "os exec prefix",
			importPath: "os/exec",
			inTest:     false,
			wantValid:  false,
			wantRule:   "module-hosted-import",
		},
		{
			name:       "io ioutil",
			importPath: "io/ioutil",
			inTest:     false,
			wantValid:  false,
			wantRule:   "module-hosted-import",
		},
		{
			name:       "crypto tls",
			importPath: "crypto/tls",
			inTest:     false,
			wantValid:  false,
			wantRule:   "module-hosted-import",
		},
		{
			name:       "log syslog",
			importPath: "log/syslog",
			inTest:     false,
			wantValid:  false,
			wantRule:   "module-hosted-import",
		},
		{
			name:       "go bare",
			importPath: "go",
			inTest:     false,
			wantValid:  false,
			wantRule:   "module-hosted-import",
		},
		{
			name:       "go build prefix",
			importPath: "go/build",
			inTest:     false,
			wantValid:  false,
			wantRule:   "module-hosted-import",
		},
		{
			name:       "reflect",
			importPath: "reflect",
			inTest:     false,
			wantValid:  false,
			wantRule:   "module-hosted-import",
		},
		{
			name:       "runtime bare",
			importPath: "runtime",
			inTest:     false,
			wantValid:  false,
			wantRule:   "module-hosted-import",
		},
		{
			name:       "runtime metrics prefix",
			importPath: "runtime/metrics",
			inTest:     false,
			wantValid:  false,
			wantRule:   "module-hosted-import",
		},
		{
			name:       "flag",
			importPath: "flag",
			inTest:     false,
			wantValid:  false,
			wantRule:   "module-hosted-import",
		},
		{
			name:       "testing in non-test file",
			importPath: "testing",
			inTest:     false,
			wantValid:  false,
			wantRule:   "module-hosted-import",
		},
		{
			name:       "testing iotest in non-test file",
			importPath: "testing/iotest",
			inTest:     false,
			wantValid:  false,
			wantRule:   "module-hosted-import",
		},
		{
			name:       "testing in test file",
			importPath: "testing",
			inTest:     true,
			wantValid:  true,
			wantRule:   "",
		},
		{
			name:       "os in test file still blocked",
			importPath: "os",
			inTest:     true,
			wantValid:  false,
			wantRule:   "module-hosted-import",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := "store/probe.go"
			content := "package store\n\nimport (\n\t\"" + tt.importPath + "\"\n)\n\nfunc x() {}\n"
			if tt.inTest {
				path = "store/probe_test.go"
				content = "package store_test\n\nimport (\n\t\"" + tt.importPath + "\"\n)\n\nfunc x() {}\n"
			}
			project := hostedProbeProject(map[string]string{path: content})
			report := modgen.NewHostedPolicyValidator(nil).Validate(context.Background(), project)
			assert.Equal(t, tt.wantValid, report.Valid)
			if tt.wantRule != "" {
				assert.Contains(t, reportRules(report), tt.wantRule)
			}
		})
	}
}

func TestHostedPolicyDotImportCalls(t *testing.T) {
	tests := []struct {
		name       string
		importPath string
		call       string
	}{
		{
			name:       "dot net http get",
			importPath: "net/http",
			call:       "Get",
		},
		{
			name:       "dot database sql open",
			importPath: "database/sql",
			call:       "Open",
		},
		{
			name:       "dot filepath walk",
			importPath: "path/filepath",
			call:       "Walk",
		},
		{
			name:       "dot zip open reader",
			importPath: "archive/zip",
			call:       "OpenReader",
		},
		{
			name:       "dot chi middleware profiler",
			importPath: "github.com/go-chi/chi/v5/middleware",
			call:       "Profiler",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			project := hostedProbeProject(map[string]string{
				"store/dot.go": "package store\n\nimport (\n\t. \"" + tt.importPath + "\"\n)\n\nvar _ = " + tt.call + "\n",
			})
			report := modgen.NewHostedPolicyValidator(nil).Validate(context.Background(), project)
			assert.False(t, report.Valid)
			assert.Contains(t, reportRules(report), "module-hosted-call")
		})
	}
}

func TestHostedPolicyTestScopeCalls(t *testing.T) {
	tests := []struct {
		name      string
		path      string
		content   string
		wantValid bool
		wantRule  string
	}{
		{
			name:      "success - http get in test file",
			path:      "store/probe_test.go",
			content:   "package store_test\n\nimport (\n\t\"net/http\"\n)\n\nvar _ = http.Get\n",
			wantValid: true,
			wantRule:  "",
		},
		{
			name:      "success - sql open in test file",
			path:      "store/probe_test.go",
			content:   "package store_test\n\nimport (\n\t\"database/sql\"\n)\n\nvar _ = sql.Open\n",
			wantValid: true,
			wantRule:  "",
		},
		{
			name:      "error - http get in testutil helper",
			path:      "testutil/helper.go",
			content:   "package testutil\n\nimport (\n\t\"net/http\"\n)\n\nvar _ = http.Get\n",
			wantValid: false,
			wantRule:  "module-hosted-call",
		},
		{
			name:      "success - testing import in testutil",
			path:      "testutil/helper.go",
			content:   "package testutil\n\nimport (\n\t\"testing\"\n)\n\nfunc y(t *testing.T) {\n\t_ = t\n}\n",
			wantValid: true,
			wantRule:  "",
		},
		{
			name:      "error - os import in testutil helper",
			path:      "testutil/helper.go",
			content:   "package testutil\n\nimport (\n\t\"os\"\n)\n\nvar _ = os.Getenv\n",
			wantValid: false,
			wantRule:  "module-hosted-import",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			project := hostedProbeProject(map[string]string{tt.path: tt.content})
			report := modgen.NewHostedPolicyValidator(nil).Validate(context.Background(), project)
			assert.Equal(t, tt.wantValid, report.Valid)
			if tt.wantRule != "" {
				assert.Contains(t, reportRules(report), tt.wantRule)
			}
		})
	}
}

func TestDefaultValidatorAllowsHostedOnly(t *testing.T) {
	tests := []struct {
		name    string
		files   map[string]string
		wantErr bool
	}{
		{
			name: "success - os import passes default gate",
			files: map[string]string{
				"store/os.go": "package store\n\nimport (\n\t\"os\"\n)\n\nvar _ = os.Getenv\n",
			},
			wantErr: false,
		},
		{
			name: "success - http get passes default gate",
			files: map[string]string{
				"store/get.go": "package store\n\nimport (\n\t\"net/http\"\n)\n\nvar _ = http.Get\n",
			},
			wantErr: false,
		},
		{
			name: "success - sql open passes default gate",
			files: map[string]string{
				"store/open.go": "package store\n\nimport (\n\t\"database/sql\"\n)\n\nvar _ = sql.Open\n",
			},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			report := modgen.NewValidator().Validate(context.Background(), hostedProbeProject(tt.files))
			require.Equal(t, tt.wantErr, false)
			assert.True(t, report.Valid)
			assert.NotContains(t, reportRules(report), "module-hosted-import")
			assert.NotContains(t, reportRules(report), "module-hosted-call")
		})
	}
}

func TestHostedPolicyUnparsableFile(t *testing.T) {
	project := hostedProbeProject(map[string]string{
		"store/bad.go": "package store\nfunc (",
	})
	report := modgen.NewHostedPolicyValidator(nil).Validate(context.Background(), project)
	assert.False(t, report.Valid)
	assert.Contains(t, reportRules(report), "module-go-parse")
	assert.Contains(t, reportRules(report), "module-hosted-parse")
}

type permissiveInner struct{}

func (permissiveInner) Validate(context.Context, modgen.Project) modgen.ValidationReport {
	return modgen.NewValidationReport(true, nil)
}

func TestHostedPolicyUnparsableFilePermissiveInner(t *testing.T) {
	project := hostedProbeProject(map[string]string{
		"store/bad.go": "package store\nfunc (",
	})
	report := modgen.NewHostedPolicyValidator(permissiveInner{}).Validate(context.Background(), project)
	assert.False(t, report.Valid)
	assert.Contains(t, reportRules(report), "module-hosted-parse")
}

func TestHostedPolicyNonTestImports(t *testing.T) {
	tests := []struct {
		name      string
		path      string
		content   string
		wantValid bool
		wantRule  string
	}{
		{
			name:      "error - chi middleware in store file",
			path:      "store/mw.go",
			content:   "package store\n\nimport (\n\t\"github.com/go-chi/chi/v5/middleware\"\n)\n\nvar _ = middleware.Logger\n",
			wantValid: false,
			wantRule:  "module-hosted-import",
		},
		{
			name:      "success - chi middleware in test file",
			path:      "store/mw_test.go",
			content:   "package store_test\n\nimport (\n\t\"github.com/go-chi/chi/v5/middleware\"\n)\n\nvar _ = middleware.Logger\n",
			wantValid: true,
			wantRule:  "",
		},
		{
			name:      "error - testify assert in store file",
			path:      "store/assert.go",
			content:   "package store\n\nimport (\n\t\"github.com/stretchr/testify/assert\"\n)\n\nvar _ = assert.NoError\n",
			wantValid: false,
			wantRule:  "module-hosted-import",
		},
		{
			name:      "error - testify require in store file",
			path:      "store/require.go",
			content:   "package store\n\nimport (\n\t\"github.com/stretchr/testify/require\"\n)\n\nvar _ = require.NoError\n",
			wantValid: false,
			wantRule:  "module-hosted-import",
		},
		{
			name:      "error - spew in store file",
			path:      "store/spew.go",
			content:   "package store\n\nimport (\n\t\"github.com/davecgh/go-spew/spew\"\n)\n\nvar _ = spew.Sdump\n",
			wantValid: false,
			wantRule:  "module-hosted-import",
		},
		{
			name:      "error - yaml in store file",
			path:      "store/yaml.go",
			content:   "package store\n\nimport (\n\t\"gopkg.in/yaml.v3\"\n)\n\nvar _ = yaml.Marshal\n",
			wantValid: false,
			wantRule:  "module-hosted-import",
		},
		{
			name:      "success - testify in test file",
			path:      "store/assert_test.go",
			content:   "package store_test\n\nimport (\n\t\"github.com/stretchr/testify/assert\"\n)\n\nvar _ = assert.NoError\n",
			wantValid: true,
			wantRule:  "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			project := hostedProbeProject(map[string]string{tt.path: tt.content})
			report := modgen.NewHostedPolicyValidator(nil).Validate(context.Background(), project)
			assert.Equal(t, tt.wantValid, report.Valid)
			if tt.wantRule != "" {
				assert.Contains(t, reportRules(report), tt.wantRule)
			}
		})
	}
}

func TestHostedPolicyMuxHandleCalls(t *testing.T) {
	tests := []struct {
		name     string
		selector string
	}{
		{
			name:     "http DefaultServeMux",
			selector: "DefaultServeMux",
		},
		{
			name:     "http Handle",
			selector: "Handle",
		},
		{
			name:     "http HandleFunc",
			selector: "HandleFunc",
		},
		{
			name:     "http ServeFileFS",
			selector: "ServeFileFS",
		},
		{
			name:     "http FileServerFS",
			selector: "FileServerFS",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			project := hostedProbeProject(map[string]string{
				"store/probe.go": "package store\n\nimport (\n\t\"net/http\"\n)\n\nvar _ = http." + tt.selector + "\n",
			})
			report := modgen.NewHostedPolicyValidator(nil).Validate(context.Background(), project)
			assert.False(t, report.Valid)
			assert.Contains(t, reportRules(report), "module-hosted-call")
		})
	}
}

func TestHostedPolicyPprofMount(t *testing.T) {
	project := hostedProbeProject(map[string]string{
		"api/debug.go": "package api\n\nimport (\n\t\"net/http\"\n\t\"github.com/go-chi/chi/v5\"\n\t\"github.com/aristorinjuang/lesstruct/kernel/httpx\"\n)\n\nfunc x(r chi.Router) {\n\t_ = httpx.Success\n\tr.Mount(\"/dbg\", http.StripPrefix(\"/dbg\", http.DefaultServeMux))\n}\n",
	})
	report := modgen.NewHostedPolicyValidator(nil).Validate(context.Background(), project)
	assert.False(t, report.Valid)
	assert.Contains(t, reportRules(report), "module-hosted-call")
}

func TestHostedPolicyAllowedIdioms(t *testing.T) {
	tests := []struct {
		name    string
		path    string
		content string
	}{
		{
			name:    "filepath Join",
			path:    "store/join.go",
			content: "package store\n\nimport (\n\t\"path/filepath\"\n)\n\nvar _ = filepath.Join\n",
		},
		{
			name:    "template New Parse",
			path:    "store/parse.go",
			content: "package store\n\nimport (\n\t\"text/template\"\n)\n\nfunc x() {\n\t_, _ = template.New(\"x\").Parse(\"y\")\n}\n",
		},
		{
			name:    "zip NewReader",
			path:    "store/reader.go",
			content: "package store\n\nimport (\n\t\"archive/zip\"\n)\n\nvar _ = zip.NewReader\n",
		},
		{
			name:    "middleware Logger in test file",
			path:    "store/mw_test.go",
			content: "package store_test\n\nimport (\n\t\"github.com/go-chi/chi/v5/middleware\"\n)\n\nvar _ = middleware.Logger\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			project := hostedProbeProject(map[string]string{tt.path: tt.content})
			report := modgen.NewHostedPolicyValidator(nil).Validate(context.Background(), project)
			assert.True(t, report.Valid)
		})
	}
}

func TestHostedPolicyHttptestScope(t *testing.T) {
	tests := []struct {
		name      string
		path      string
		content   string
		wantValid bool
		wantRule  string
	}{
		{
			name:      "success - httptest in test file passes the hosted gate",
			path:      "api/handler_test.go",
			content:   "package api_test\n\nimport (\n\t\"net/http/httptest\"\n)\n\nvar _ = httptest.NewRecorder\n",
			wantValid: true,
			wantRule:  "",
		},
		{
			name:      "error - httptest in testutil helper",
			path:      "testutil/helper.go",
			content:   "package testutil\n\nimport (\n\t\"net/http/httptest\"\n)\n\nvar _ = httptest.NewRecorder\n",
			wantValid: false,
			wantRule:  "module-go-net",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			project := hostedProbeProject(map[string]string{tt.path: tt.content})
			report := modgen.NewHostedPolicyValidator(nil).Validate(context.Background(), project)
			assert.Equal(t, tt.wantValid, report.Valid)
			if tt.wantRule != "" {
				assert.Contains(t, reportRules(report), tt.wantRule)
			}
		})
	}
}
