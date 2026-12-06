package themegen

import (
	"context"
)

// strictValidator composes the default validator with the generated-content
// scan so untrusted themes (uploads, multi-tenant hosts) fail on script
// elements, inline handlers, javascript: URLs, and root/ files. Pass it as
// the validator argument to NewService where Cloud passes nil today:
// generation's repair loop, activation, and upload then all see the scan
// findings. Core's own install keeps trusting operator themes unless a host
// opts in.
type strictValidator struct {
	base ThemeValidator
}

func (v strictValidator) Validate(ctx context.Context, theme Theme) ValidationReport {
	report := v.base.Validate(ctx, theme)
	return mergeScanFindings(report, ScanGeneratedThemeFiles(theme.Files))
}

// NewStrictValidator builds the strict theme validator for untrusted themes:
// the default validator's findings plus ScanGeneratedThemeFiles.
func NewStrictValidator() ThemeValidator {
	return strictValidator{base: NewValidator()}
}
