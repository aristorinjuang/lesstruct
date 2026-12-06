package blog

import (
	"io/fs"

	themegendomain "github.com/aristorinjuang/lesstruct/modules/themegen/domain"
	"github.com/aristorinjuang/lesstruct/pkg/themecheck"
)

// readThemeTemplateSources renders the edition's embedded page templates into
// the prompt source block. It delegates to the shared themecheck package so
// prompts and validation read the same sources.
func readThemeTemplateSources(files fs.FS) string {
	return themecheck.ReadThemeTemplateSources(files)
}

// newThemeValidator builds the composed validator: the domain file/CSS checks
// plus template parse and smoke render for the configured post-type slugs. It
// delegates to the shared themecheck package so embedders reuse the same gate
// without importing internal/.
func newThemeValidator(postTypeSlugs []string) themegendomain.ThemeValidator {
	return themecheck.NewValidator(nil, postTypeSlugs...)
}
