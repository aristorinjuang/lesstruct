// Package admin owns this module's admin-shell manifest: the declarative UI
// the single admin SPA renders for post types.
package admin

import (
	"github.com/aristorinjuang/lesstruct/kernel"
)

// Manifest returns this module's admin-shell extensions: the Post Types
// navigation entry. The panel page owns the shell route it points at.
func Manifest() kernel.AdminExtensionManifest {
	return kernel.AdminExtensionManifest{
		MenuEntries: []kernel.AdminMenuEntry{
			{Label: "Post Types", Path: "/post-types", Icon: "document-text"},
		},
	}
}
