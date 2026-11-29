// Package testutil provides the kernel fixture module tests run against.
package testutil

import (
	"github.com/aristorinjuang/lesstruct/kernel"
	"github.com/aristorinjuang/lesstruct/modules/reactions"
)

// NewModule builds the reactions module. It carries no construction options in
// this slice; later slices extend the fixture alongside the module.
func NewModule() *reactions.Module {
	return reactions.New()
}

// Kernel returns a bare host for Init testing.
func Kernel() kernel.Kernel {
	return kernel.NewHost(nil)
}
