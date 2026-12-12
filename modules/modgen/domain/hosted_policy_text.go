package modgen

import (
	"maps"
	"slices"
	"strings"
)

// prefixStars renders import prefixes as wildcard entries: "os/" reads
// "os/*".
func prefixStars(prefixes []string) []string {
	out := make([]string, 0, len(prefixes))
	for _, prefix := range prefixes {
		out = append(out, prefix+"*")
	}
	return out
}

// prefixTrees renders import prefixes as package trees: "example.com/mod"
// reads "example.com/mod/...", covering the root and its subpackages.
func prefixTrees(prefixes []string) []string {
	out := make([]string, 0, len(prefixes)*2)
	for _, prefix := range prefixes {
		out = append(out, prefix, prefix+"/...")
	}
	return out
}

// HostedPolicyText renders the hosted policy as prose for generator
// instructions. Every list below is read from the same tables the validator
// enforces, so a copied text cannot drift from the gate: add a rule to the
// validator and the text carries it. The chi middleware and test-dependency
// blocks go beyond Lesstruct Cloud's verbatim list.
func HostedPolicyText() string {
	var b strings.Builder
	b.WriteString("Hosted policy for generated modules (enforced on top of the default gate).\n\n")

	b.WriteString("Refused imports in every Go file: ")
	every := append(slices.Clone(hostedBlockedImportExact), prefixStars(hostedBlockedImportPrefixes)...)
	b.WriteString(strings.Join(slices.Sorted(slices.Values(every)), ", "))
	b.WriteString(".\n\n")

	b.WriteString("Refused imports outside test scope (_test.go files and testutil/): testing, testing/*")
	nonTest := append(slices.Clone(hostedBlockedNonTestImports), prefixTrees(hostedBlockedNonTestPrefixes)...)
	for _, path := range slices.Sorted(slices.Values(nonTest)) {
		b.WriteString(", ")
		b.WriteString(path)
	}
	b.WriteString(".\n\n")

	b.WriteString("Refused calls in non-test files (_test.go files only are exempt): ")
	calls := make([]string, 0)
	for _, pkg := range slices.Sorted(maps.Keys(hostedBlockedCalls)) {
		for _, name := range hostedBlockedCalls[pkg] {
			calls = append(calls, pkg+"."+name)
		}
	}
	b.WriteString(strings.Join(slices.Sorted(slices.Values(calls)), ", "))
	b.WriteString(".\n\n")

	b.WriteString("The template methods ")
	b.WriteString(strings.Join(slices.Sorted(slices.Values(slices.Clone(hostedMethodCalls))), " and "))
	b.WriteString(" are refused on any receiver, and dot imports of watched packages are refused. Files that do not parse fail closed.")
	return b.String()
}
