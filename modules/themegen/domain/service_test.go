package themegen_test

import (
	"strings"
	"testing"

	themegendomain "github.com/aristorinjuang/lesstruct/modules/themegen/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateThemeName(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{
			name:    "success - simple slug",
			input:   "midnight-serif",
			wantErr: false,
		},
		{
			name:    "success - minimal length",
			input:   "ab",
			wantErr: false,
		},
		{
			name:    "error - reserved default",
			input:   "default",
			wantErr: true,
		},
		{
			name:    "error - reserved theme-default",
			input:   "theme-default",
			wantErr: true,
		},
		{
			name:    "error - reserved theme-storefront",
			input:   "theme-storefront",
			wantErr: true,
		},
		{
			name:    "error - too short",
			input:   "a",
			wantErr: true,
		},
		{
			name:    "error - uppercase",
			input:   "Midnight",
			wantErr: true,
		},
		{
			name:    "error - leading dash",
			input:   "-midnight",
			wantErr: true,
		},
		{
			name:    "error - empty",
			input:   "",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := themegendomain.ValidateThemeName(tt.input)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestValidateThemeFiles(t *testing.T) {
	tests := []struct {
		name    string
		input   map[string]string
		wantErr bool
	}{
		{
			name: "success - base css only",
			input: map[string]string{
				"static/base.css": ":root{--color-bg:#fff}",
			},
			wantErr: false,
		},
		{
			name: "success - both css",
			input: map[string]string{
				"static/base.css":  ":root{}",
				"static/style.css": ".btn{}",
			},
			wantErr: false,
		},
		{
			name: "error - missing css",
			input: map[string]string{
				"README.md": "hello",
			},
			wantErr: true,
		},
		{
			name:    "error - empty map",
			input:   map[string]string{},
			wantErr: true,
		},
		{
			name: "error - traversal",
			input: map[string]string{
				"static/base.css": ":root{}",
				"../evil.css":     "x",
			},
			wantErr: true,
		},
		{
			name: "error - absolute path",
			input: map[string]string{
				"static/base.css": ":root{}",
				"/etc/passwd":     "x",
			},
			wantErr: true,
		},
		{
			name: "error - dotfile",
			input: map[string]string{
				"static/base.css": ":root{}",
				"static/.hidden":  "x",
			},
			wantErr: true,
		},
		{
			name: "error - per-file cap",
			input: map[string]string{
				"static/base.css":  ":root{}",
				"static/style.css": strings.Repeat("a", (512<<10)+1),
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := themegendomain.ValidateThemeFiles(tt.input)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestScanGeneratedThemeFiles(t *testing.T) {
	tests := []struct {
		name      string
		input     map[string]string
		wantRules []string
	}{
		{
			name: "success - clean stylesheets",
			input: map[string]string{
				"static/base.css":  ":root{}",
				"static/style.css": ".btn{color:red}",
			},
			wantRules: nil,
		},
		{
			name: "success - clean template",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<main><h1>Hi</h1></main>{{end}}`,
			},
			wantRules: nil,
		},
		{
			name: "error - inline script in template",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<main><script>alert(1)</script></main>{{end}}`,
			},
			wantRules: []string{"template-script"},
		},
		{
			name: "error - uppercase script tag",
			input: map[string]string{
				"static/base.css":     ":root{}",
				"templates/post.html": `{{define "body"}}<SCRIPT SRC="/static/x.js"></SCRIPT>{{end}}`,
			},
			wantRules: []string{"template-script"},
		},
		{
			name: "error - event handler in template",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<img src="/static/a.webp" onerror="alert(1)">{{end}}`,
			},
			wantRules: []string{"template-handler"},
		},
		{
			name: "error - slash-separated handler without space",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<svg/onload=alert(1)>{{end}}`,
			},
			wantRules: []string{"template-handler"},
		},
		{
			name: "error - uppercase handler with spaces",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<body ONLOAD = "alert(1)">{{end}}`,
			},
			wantRules: []string{"template-handler"},
		},
		{
			name: "error - javascript url in template",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<a href="JaVaScRiPt:alert(1)">x</a>{{end}}`,
			},
			wantRules: []string{"template-js-url"},
		},
		{
			name: "error - script in static html",
			input: map[string]string{
				"static/base.css":   ":root{}",
				"static/about.html": `<script src="/static/evil.js"></script>`,
			},
			wantRules: []string{"template-script"},
		},
		{
			name: "error - handler in static svg",
			input: map[string]string{
				"static/base.css": ":root{}",
				"static/logo.svg": `<svg onload="alert(1)"></svg>`,
			},
			wantRules: []string{"template-handler"},
		},
		{
			name: "error - root file in generated theme",
			input: map[string]string{
				"static/base.css": ":root{}",
				"root/sw.js":      "self.addEventListener('fetch',()=>{})",
			},
			wantRules: []string{"theme-root-file"},
		},
		{
			name: "error - findings sort by path",
			input: map[string]string{
				"templates/index.html": `{{define "body"}}<script>alert(1)</script>{{end}}`,
				"static/base.css":      ":root{}",
				"root/sw.js":           "x",
			},
			wantRules: []string{"theme-root-file", "template-script"},
		},
		{
			name: "success - data attribute mentioning handler is ignored",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<div data-onclick="hint">x</div>{{end}}`,
			},
			wantRules: nil,
		},
		{
			name: "success - on-prefixed names with non-letters are ignored",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<div on-click="x" on2="y" data-once="1">t</div>{{end}}`,
			},
			wantRules: nil,
		},
		{
			name: "error - template action in handler name",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<div on{{.Event}}=alert(1)>x</div>{{end}}`,
			},
			wantRules: []string{"template-handler"},
		},
		{
			name: "error - javascript with tab is rejected",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": "{{define \"body\"}}<a href=\"java\tScript:alert(1)\">x</a>{{end}}",
			},
			wantRules: []string{"template-js-url"},
		},
		{
			name: "error - srcdoc with handler is rejected",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<iframe srcdoc="<svg onload=alert(1)>"></iframe>{{end}}`,
			},
			wantRules: []string{"template-script"},
		},
		{
			name: "error - srcdoc with javascript url is rejected",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<iframe srcdoc="<a href='javascript:alert(1)'>x</a>"></iframe>{{end}}`,
			},
			wantRules: []string{"template-script", "template-js-url"},
		},
		{
			name: "error - entity-encoded javascript in srcdoc is rejected",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<iframe srcdoc="&lt;a href='java&#115;cript:alert(1)'&gt;"></iframe>{{end}}`,
			},
			wantRules: []string{"template-script", "template-js-url"},
		},
		{
			name: "error - entity-encoded script in srcdoc is rejected",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<iframe srcdoc="&lt;script&gt;alert(1)&lt;/script&gt;"></iframe>{{end}}`,
			},
			wantRules: []string{"template-script"},
		},
		{
			name: "success - class mentioning on-sale is ignored",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<div class="btn on-sale">x</div>{{end}}`,
			},
			wantRules: nil,
		},
		{
			name: "success - stylesheet content is never scanned",
			input: map[string]string{
				"static/base.css":  ":root{}",
				"static/style.css": ".btn{color:red}",
			},
			wantRules: nil,
		},
		{
			name: "error - xmp wrapper hides handler",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<svg><xmp><img src=x onerror=alert(1)></xmp></svg>{{end}}`,
			},
			wantRules: []string{"template-handler", "template-raw-text"},
		},
		{
			name: "error - noscript wrapper hides handler",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<svg><noscript><img src=x onerror=alert(1)></noscript></svg>{{end}}`,
			},
			wantRules: []string{"template-handler", "template-raw-text"},
		},
		{
			name: "error - control-flow split handler name",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<img src=x o{{if false}}z{{end}}nerror=alert(1)>{{end}}`,
			},
			wantRules: []string{"template-handler"},
		},
		{
			name: "error - comment split handler name",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<img src=x {{/* }} */}}onerror=alert(1)>{{end}}`,
			},
			wantRules: []string{"template-handler"},
		},
		{
			name: "error - declaration split handler name",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<img src=x {{$x := "a}}b"}}onerror=alert(1)>{{end}}`,
			},
			wantRules: []string{"template-handler"},
		},
		{
			name: "error - printing action split scheme",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<a href="{{"java"}}script:alert(1)">x</a>{{end}}`,
			},
			wantRules: []string{"template-js-url"},
		},
		{
			name: "error - entity-encoded javascript href",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<a href="java&#115;cript:alert(1)">x</a>{{end}}`,
			},
			wantRules: []string{"template-js-url"},
		},
		{
			name: "error - template invocation in href scheme",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<a href="{{template "j"}}script:alert(1)">x</a>{{end}}`,
			},
			wantRules: []string{"template-js-url"},
		},
		{
			name: "error - forged script tag from printing action",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<scr{{"i"}}pt>alert(1)</scr{{"i"}}pt>{{end}}`,
			},
			wantRules: []string{"template-dynamic-attr"},
		},
		{
			name: "error - fully dynamic attribute name",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<div {{.Attrs}}=x>y</div>{{end}}`,
			},
			wantRules: []string{"template-dynamic-attr"},
		},
		{
			name: "success - conditional boolean attribute stays legal",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<input {{if .X}}required{{end}} name="a">{{end}}`,
			},
			wantRules: nil,
		},
		{
			name: "success - conditional class attribute stays legal",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<a href="/"{{if .IsActive}} class="active"{{end}}>x</a>{{end}}`,
			},
			wantRules: nil,
		},
		{
			name: "success - action-suffixed href stays legal",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<a href="/posts/{{.Slug}}#comments">x</a>{{end}}`,
			},
			wantRules: nil,
		},
		{
			name: "success - prose mentioning java script stays clean",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<main><p>java script: a language note</p></main>{{end}}`,
			},
			wantRules: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			findings := themegendomain.ScanGeneratedThemeFiles(tt.input)
			var rules []string
			for _, finding := range findings {
				assert.Equal(t, themegendomain.FindingSeverityError, finding.Severity)
				rules = append(rules, finding.Rule)
			}
			assert.Equal(t, tt.wantRules, rules)
		})
	}
}

func TestScanGeneratedThemeFilesFunctionCalls(t *testing.T) {
	tests := []struct {
		name      string
		input     map[string]string
		wantRules []string
	}{
		{
			name: "success - function call plus conditional attribute block stays legal",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `<p>{{t .Lang "ui.hello"}}</p><img src="{{.Image}}" class="card"{{if .Eager}} loading="eager"{{else}} loading="lazy"{{end}}>`,
			},
			wantRules: nil,
		},
		{
			name: "success - conditional attribute block without function call stays legal",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `<p>{{.Hello}}</p><img src="{{.Image}}" class="card"{{if .Eager}} loading="eager"{{else}} loading="lazy"{{end}}>`,
			},
			wantRules: nil,
		},
		{
			name: "success - function call without conditional attribute block stays legal",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `<p>{{t .Lang "ui.hello"}}</p><img src="{{.Image}}" class="card" loading="lazy">`,
			},
			wantRules: nil,
		},
		{
			name: "error - genuine dynamic tag name with function call stays rejected",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `<p>{{t .Lang "ui.hello"}}</p><{{.Tag}} onclick="x()">`,
			},
			wantRules: []string{"template-handler", "template-dynamic-attr"},
		},
		{
			name: "success - candy-pop conditional loading attributes with range vars stays legal",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}{{range $i, $post := .Posts}}<img src="{{$post.ImageURL}}" alt="{{$post.Title}}" class="post-card__image"{{if eq $i 0}} loading="eager" fetchpriority="high"{{else}} loading="lazy" decoding="async"{{end}}>{{end}}{{end}}`,
			},
			wantRules: nil,
		},
		{
			name: "success - embedded hidden attribute with function call stays legal",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<span class="reactions-count" data-reaction-count{{if eq .Reactions.Claps 0}} hidden{{end}}>{{t .Lang "ui.hello"}}</span>{{end}}`,
			},
			wantRules: nil,
		},
		{
			name: "error - branch-forged handler with function call stays rejected",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<p>{{t .Lang "ui.hello"}}</p><img src="x" o{{if .X}}z{{end}}nerror="alert(1)">{{end}}`,
			},
			wantRules: []string{"template-handler"},
		},
		{
			name: "error - fully dynamic attribute name with function call stays rejected",
			input: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<p>{{t .Lang "ui.hello"}}</p><div {{.Attrs}}="x">y</div>{{end}}`,
			},
			wantRules: []string{"template-dynamic-attr"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			findings := themegendomain.ScanGeneratedThemeFiles(tt.input)
			var rules []string
			for _, finding := range findings {
				assert.Equal(t, themegendomain.FindingSeverityError, finding.Severity)
				rules = append(rules, finding.Rule)
			}
			assert.Equal(t, tt.wantRules, rules)
		})
	}
}

func TestParseThemeEnvelope(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		edition  themegendomain.Edition
		expected string
		wantErr  bool
	}{
		{
			name:     "success - valid envelope",
			input:    `{"name":"midnight-serif","rationale":"Dark editorial.","files":{"static/base.css":":root{}","static/style.css":".btn{}"}}`,
			edition:  themegendomain.EditionBlog,
			expected: "midnight-serif",
			wantErr:  false,
		},
		{
			name:    "error - fences rejected via invalid json",
			input:   "Here is your theme:\n```json\n{\"name\":\"x\"}\n```",
			edition: themegendomain.EditionBlog,
			wantErr: true,
		},
		{
			name:    "error - not json",
			input:   "not json at all",
			edition: themegendomain.EditionBlog,
			wantErr: true,
		},
		{
			name:    "error - missing files",
			input:   `{"name":"midnight-serif","rationale":"x","files":{}}`,
			edition: themegendomain.EditionBlog,
			wantErr: true,
		},
		{
			name:    "error - reserved name",
			input:   `{"name":"default","rationale":"x","files":{"static/base.css":":root{}"}}`,
			edition: themegendomain.EditionBlog,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			theme, err := themegendomain.ParseThemeEnvelope(tt.input, tt.edition)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.expected, theme.Name)
		})
	}
}

func TestValidateBrief(t *testing.T) {
	badName := themegendomain.NewBrief("A dark editorial theme for a blog", "dark", false)
	badName.Name = "Bad Name!"
	named := themegendomain.NewBrief("A dark editorial theme for a blog", "dark", false)
	named.Name = "candle-shop"

	tests := []struct {
		name    string
		input   themegendomain.Brief
		wantErr bool
	}{
		{
			name:    "success - valid brief",
			input:   themegendomain.NewBrief("A dark editorial theme for a blog", "dark", false),
			wantErr: false,
		},
		{
			name:    "success - valid pinned name",
			input:   named,
			wantErr: false,
		},
		{
			name:    "error - empty description",
			input:   themegendomain.NewBrief("  ", "", false),
			wantErr: true,
		},
		{
			name:    "error - too long",
			input:   themegendomain.NewBrief(strings.Repeat("a", 5001), "", false),
			wantErr: true,
		},
		{
			name:    "error - invalid pinned name",
			input:   badName,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := themegendomain.ValidateBrief(tt.input)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestHasInlineHandler(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  bool
	}{
		{
			name:  "success - clean markup",
			input: `<main><h1>Hi</h1></main>`,
			want:  false,
		},
		{
			name:  "error - slash handler",
			input: `<svg/onload=alert(1)>`,
			want:  true,
		},
		{
			name:  "error - action-completed name",
			input: `<div on{{.Event}}=alert(1)>`,
			want:  true,
		},
		{
			name:  "success - on-prefixed non-letters",
			input: `<div on-click="x">t</div>`,
			want:  false,
		},
		{
			name:  "error - conditional style wrapper is revealed",
			input: `{{if false}}<style>{{end}}<svg onload=alert(1)>{{if false}}</style>{{end}}`,
			want:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, themegendomain.HasInlineHandler(tt.input))
		})
	}
}
