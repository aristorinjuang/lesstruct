package infrastructure_test

import (
	"testing"

	plugingendomain "github.com/aristorinjuang/lesstruct/modules/plugingen/domain"
	"github.com/aristorinjuang/lesstruct/modules/plugingen/infrastructure"
	"github.com/stretchr/testify/assert"
)

func TestBuildRevisePrompt(t *testing.T) {
	granted := plugingendomain.NewProject("my-plugin", "go", []string{"before_save"}, []string{"log_info", "http_get"}, map[string]string{"main.go": "package main\nfunc main() {}"}, "")
	granted.HTTPPatterns = []string{"https://api.example.com/*"}
	granted.DBPermissions = []string{"read:content"}

	tests := []struct {
		name         string
		brief        plugingendomain.Brief
		previous     plugingendomain.Project
		feedback     []string
		wantContains []string
	}{
		{
			name:     "success - lists feedback and pins the name",
			brief:    plugingendomain.NewBrief("Uppercase titles", "go", []string{"before_save"}, nil),
			previous: granted,
			feedback: []string{"log a shorter message", "keep the hook"},
			wantContains: []string{
				`"my-plugin"`,
				"log a shorter message",
				"keep the hook",
				"byte-identical",
				"main.go",
				"full corrected JSON envelope",
				"Hooks: before_save",
				"Capabilities: log_info, http_get",
				"HTTP patterns: https://api.example.com/*",
				"DB permissions: read:content",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := infrastructure.BuildRevisePrompt(tt.brief, tt.previous, tt.feedback)
			for _, want := range tt.wantContains {
				assert.Contains(t, got, want)
			}
		})
	}
}

func TestBuildSystemPromptMemoryProtocol(t *testing.T) {
	tests := []struct {
		name         string
		sources      plugingendomain.PluginSources
		wantContains []string
	}{
		{
			name:    "success - system prompt carries the verbatim memory snippet",
			sources: plugingendomain.NewPluginSources("", ""),
			wantContains: []string{
				"unsafe.Slice((*byte)(unsafe.Pointer(uintptr(offset))), length)",
				"return uint32(uintptr(unsafe.Pointer(&resultBuf[0])))",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := infrastructure.BuildSystemPrompt(tt.sources)
			for _, want := range tt.wantContains {
				assert.Contains(t, got, want)
			}
		})
	}
}
