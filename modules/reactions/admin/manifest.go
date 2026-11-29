// Package admin owns this module's admin-shell manifest: the declarative UI
// the single admin SPA renders for reactions.
package admin

import (
	"github.com/aristorinjuang/lesstruct/kernel"
)

// Manifest returns this module's admin-shell extensions: the read-later
// navigation entry. Clap counts render on the post page; no settings sections
// or editor extensions are declared.
func Manifest() kernel.AdminExtensionManifest {
	return kernel.AdminExtensionManifest{
		MenuEntries: []kernel.AdminMenuEntry{
			{Label: "Read later", Path: "/read-later", Icon: "bookmark"},
		},
	}
}
