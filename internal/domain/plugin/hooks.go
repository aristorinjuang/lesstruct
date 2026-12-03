package plugin

import (
	"context"
	"errors"
)

var wasmHookMapping = map[string]HookName{
	"before_save":      HookBeforeSave,
	"after_publish":    HookAfterPublish,
	"before_delete":    HookBeforeDelete,
	"after_create":     HookAfterCreate,
	"after_unpublish":  HookAfterUnpublish,
	"on_plugin_loaded": HookOnPluginLoaded,
}

type HookName string

func (h HookName) String() string {
	return string(h)
}

const (
	HookBeforeSave     HookName = "BeforeSaveContent"
	HookAfterPublish   HookName = "AfterPublishContent"
	HookBeforeDelete   HookName = "BeforeDeleteContent"
	HookAfterCreate    HookName = "AfterCreateContent"
	HookAfterUnpublish HookName = "AfterUnpublishContent"
	HookOnPluginLoaded HookName = "OnPluginLoaded"

	DefaultPriority = 100
)

type FailureMode int

const (
	FailFast FailureMode = iota
	LogAndContinue
	Fallback

	DefaultFailureMode FailureMode = FailFast
)

func (f FailureMode) String() string {
	switch f {
	case LogAndContinue:
		return "log-and-continue"
	case Fallback:
		return "fallback"
	default:
		return "fail-fast"
	}
}

func ParseFailureMode(s string) FailureMode {
	switch s {
	case "log-and-continue":
		return LogAndContinue
	case "fallback":
		return Fallback
	default:
		return FailFast
	}
}

type HookHandler func(ctx context.Context, data []byte) ([]byte, error)

type HookRegistration struct {
	PluginName      string
	HookName        HookName
	Priority        int
	Handler         HookHandler
	FailureMode     FailureMode
	FallbackHandler HookHandler
}

// HookData is the JSON structure sent to and received from plugin hooks.
type HookData struct {
	ContentID    int            `json:"contentId"`
	UserID       int            `json:"userId"`
	Title        string         `json:"title"`
	Content      string         `json:"content"`
	Tags         []string       `json:"tags"`
	Status       string         `json:"status"`
	PostType     string         `json:"postType"`
	CustomFields map[string]any `json:"customFields,omitempty"`
}

// HookResult is the parse view of a before_save hook's returned JSON. Title
// is a pointer so an absent key (no change) is distinguishable from an
// explicit empty string (invalid, rejected by ValidateTitle).
type HookResult struct {
	Title        *string        `json:"title"`
	CustomFields map[string]any `json:"customFields,omitempty"`
}

var (
	ErrHookNotFound          = errors.New("hook not found")
	ErrHookExecutionFailed   = errors.New("hook execution failed")
	ErrHookAlreadyRegistered = errors.New("hook already registered")
)

func ResolveWasmHookName(exportSuffix string) HookName {
	if canonical, ok := wasmHookMapping[exportSuffix]; ok {
		return canonical
	}
	return HookName(exportSuffix)
}
