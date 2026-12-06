package sitessr

import (
	"html/template"
	"io/fs"
)

// baseFiles resolves the embedded artifact filesystem: a non-nil base is
// authoritative, otherwise the package default installed by SetEmbeddedFS.
func baseFiles(base *BaseTheme) fs.FS {
	if base != nil {
		return base.Files
	}
	return embeddedFS
}

// baseFuncs resolves the theme funcs: a non-nil base is authoritative,
// otherwise the package default installed by SetThemeFuncs. Engine funcs
// always win on collisions at build time, so this only selects the theme
// side.
func baseFuncs(base *BaseTheme) template.FuncMap {
	if base != nil {
		return base.Funcs
	}
	return themeFuncs
}

// basePages resolves the standalone page keys: a non-nil base is
// authoritative, otherwise the package default installed by SetThemePages.
func basePages(base *BaseTheme) []string {
	if base != nil {
		return base.Pages
	}
	return themePages
}

// BaseTheme carries the embedded theme artifacts explicitly instead of
// reading package state. Core sets the package defaults once at boot, so a
// nil base keeps the current behavior; a host that renders a different base
// theme per tenant passes its own base to the WithBase constructors and
// readers and never swaps globals.
type BaseTheme struct {
	// Files is the embedded theme artifact filesystem (layouts under
	// pages/, static assets under static/).
	Files fs.FS
	// Funcs holds the extra template funcs contributed by the base theme.
	Funcs template.FuncMap
	// Pages lists the standalone page keys the base theme serves.
	Pages []string
}

// NewBaseTheme assembles an explicit base theme from its parts. Passing nil
// for funcs keeps only the engine funcs; passing nil for pages means the
// theme ships no standalone pages.
func NewBaseTheme(files fs.FS, funcs template.FuncMap, pages []string) BaseTheme {
	return BaseTheme{
		Files: files,
		Funcs: funcs,
		Pages: pages,
	}
}
