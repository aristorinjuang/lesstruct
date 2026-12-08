// Render budgets bound template execution so one pathological theme cannot
// hold a server core: every parsed template carries empty step markers at
// the head of each list (range/if/with bodies and roots), the per-render
// writer counts one step per marker plus output bytes and a wall clock, and
// exceeding any leg aborts execution with an error instead of a hang.
package sitessr

import (
	"errors"
	"html/template"
	"io"
	"text/template/parse"
	"time"
)

const (
	// defaultPageMaxSteps bounds loop iterations and template invocations
	// for one streaming page render.
	defaultPageMaxSteps = 5000000
	// defaultPageMaxBytes caps rendered output for one streaming page render.
	defaultPageMaxBytes = 8 << 20
	// defaultPageTimeout bounds wall-clock time for one streaming render.
	defaultPageTimeout = 5 * time.Second
	// defaultGateMaxSteps bounds loop iterations for one gate smoke render
	// over sample data.
	defaultGateMaxSteps = 1000000
	// defaultGateMaxBytes caps rendered output for one gate smoke render.
	defaultGateMaxBytes = 4 << 20
	// defaultGateTimeout bounds wall-clock time for one gate smoke render.
	defaultGateTimeout = 3 * time.Second
	// deadlineCheckMask checks the wall clock every 1024 steps: time.Now is
	// cheap but not free at millions of steps per render.
	deadlineCheckMask = 1023
	// maxBranchDepth caps if/range/with nesting in one parsed template set.
	// The html escaper re-analyzes range bodies on loop re-entry, so nesting
	// multiplies its work exponentially; the embedded themes peak at depth
	// 4, so 10 leaves wide headroom while keeping escape work trivial.
	maxBranchDepth = 10
	// maxBranchNodes caps the total if/range/with nodes in one parsed
	// template set. The embedded theme sets peak near 100; 512 bounds
	// escape and execution setup while staying far from legit shapes.
	maxBranchNodes = 512
)

var (
	// PageBudget bounds streaming page renders. Hosts with tiny pages may
	// tighten it; the zero value disables enforcement.
	PageBudget = RenderBudget{
		MaxSteps: defaultPageMaxSteps,
		MaxBytes: defaultPageMaxBytes,
		Timeout:  defaultPageTimeout,
	}
	// GateBudget bounds buffered smoke renders (the validation gate,
	// previews, snapshots). Sample data is tiny, so the gate fails fast on
	// pathological templates instead of burning a core.
	GateBudget = RenderBudget{
		MaxSteps: defaultGateMaxSteps,
		MaxBytes: defaultGateMaxBytes,
		Timeout:  defaultGateTimeout,
	}
)

// budgetExceededError reports which leg of the render budget aborted
// execution. Handlers map it to 500 like any render error; the gate turns
// it into a template-render finding so the theme is refused.
type budgetExceededError struct {
	reason string
}

func (e *budgetExceededError) Error() string {
	return "render budget exceeded: " + e.reason
}

// budgetedWriter counts execution steps (zero-length marker writes), output
// bytes, and elapsed time. Marker writes never reach the wrapped writer, so
// step counting adds no output in any escaping context.
type budgetedWriter struct {
	w           io.Writer
	steps       int64
	bytes       int64
	maxSteps    int64
	maxBytes    int64
	deadline    time.Time
	hasDeadline bool
}

func (w *budgetedWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		w.steps++
		if w.maxSteps > 0 && w.steps > w.maxSteps {
			return 0, &budgetExceededError{reason: "too many template steps"}
		}
		if w.hasDeadline && w.steps&deadlineCheckMask == 0 && time.Now().After(w.deadline) {
			return 0, &budgetExceededError{reason: "render timed out"}
		}
		return 0, nil
	}
	w.bytes += int64(len(p))
	if w.maxBytes > 0 && w.bytes > w.maxBytes {
		return 0, &budgetExceededError{reason: "output too large"}
	}
	if w.hasDeadline && time.Now().After(w.deadline) {
		return 0, &budgetExceededError{reason: "render timed out"}
	}
	return w.w.Write(p)
}

// withBudget wraps w so one execution enforces budget. A zero budget
// disables enforcement and returns w unwrapped.
func withBudget(w io.Writer, budget RenderBudget) io.Writer {
	if budget.MaxSteps <= 0 && budget.MaxBytes <= 0 && budget.Timeout <= 0 {
		return w
	}
	bw := &budgetedWriter{
		w:        w,
		maxSteps: budget.MaxSteps,
		maxBytes: budget.MaxBytes,
	}
	if budget.Timeout > 0 {
		bw.deadline = time.Now().Add(budget.Timeout)
		bw.hasDeadline = true
	}
	return bw
}

// instrumentParseTree inserts an empty step marker at the head of every list
// in tree: roots, range bodies, if/with branches. The executor writes every
// text node unconditionally, so each iteration and invocation counts one
// step with no output change.
func instrumentParseTree(tree *parse.Tree) {
	if tree == nil || tree.Root == nil {
		return
	}
	instrumentList(tree.Root)
}

// instrumentList prepends the marker and recurses into branch bodies.
func instrumentList(list *parse.ListNode) {
	if list == nil {
		return
	}
	marker := &parse.TextNode{NodeType: parse.NodeText, Text: []byte{}}
	list.Nodes = append([]parse.Node{marker}, list.Nodes...)
	for _, node := range list.Nodes[1:] {
		switch n := node.(type) {
		case *parse.IfNode:
			instrumentList(n.List)
			instrumentList(n.ElseList)
		case *parse.RangeNode:
			instrumentList(n.List)
			instrumentList(n.ElseList)
		case *parse.WithNode:
			instrumentList(n.List)
			instrumentList(n.ElseList)
		case *parse.ListNode:
			instrumentList(n)
		default:
		}
	}
}

// checkTemplateComplexity refuses template sets whose branch nesting or
// branch count would make the html escaper (which re-analyzes range bodies)
// or execution setup burn unbounded time. It runs at parse time, before
// the first Execute triggers lazy escaping, so pathological uploads fail
// the gate instead of a core.
func checkTemplateComplexity(tmpl *template.Template) error {
	depth, maxDepth, count := 0, 0, 0
	seen := map[*parse.Tree]bool{}
	for _, t := range tmpl.Templates() {
		if t.Tree == nil || seen[t.Tree] {
			continue
		}
		seen[t.Tree] = true
		walkBranchComplexity(t.Tree.Root, &depth, &maxDepth, &count)
		if maxDepth > maxBranchDepth || count > maxBranchNodes {
			break
		}
	}
	if maxDepth > maxBranchDepth {
		return &budgetExceededError{reason: "template nesting too deep"}
	}
	if count > maxBranchNodes {
		return &budgetExceededError{reason: "template has too many branches"}
	}
	return nil
}

// walkBranchComplexity tracks if/range/with nesting depth and total count.
func walkBranchComplexity(list *parse.ListNode, depth, maxDepth, count *int) {
	if list == nil {
		return
	}
	for _, node := range list.Nodes {
		switch n := node.(type) {
		case *parse.IfNode:
			*count++
			*depth++
			if *depth > *maxDepth {
				*maxDepth = *depth
			}
			walkBranchComplexity(n.List, depth, maxDepth, count)
			walkBranchComplexity(n.ElseList, depth, maxDepth, count)
			*depth--
		case *parse.RangeNode:
			*count++
			*depth++
			if *depth > *maxDepth {
				*maxDepth = *depth
			}
			walkBranchComplexity(n.List, depth, maxDepth, count)
			walkBranchComplexity(n.ElseList, depth, maxDepth, count)
			*depth--
		case *parse.WithNode:
			*count++
			*depth++
			if *depth > *maxDepth {
				*maxDepth = *depth
			}
			walkBranchComplexity(n.List, depth, maxDepth, count)
			walkBranchComplexity(n.ElseList, depth, maxDepth, count)
			*depth--
		case *parse.ListNode:
			walkBranchComplexity(n, depth, maxDepth, count)
		default:
		}
		if *maxDepth > maxBranchDepth || *count > maxBranchNodes {
			return
		}
	}
}

// RenderBudget bounds one template execution: steps (loop iterations and
// template invocations via empty markers), output bytes, and wall-clock
// time. The zero value disables all three legs.
type RenderBudget struct {
	// MaxSteps caps marker writes per execution; non-positive disables.
	MaxSteps int64
	// MaxBytes caps rendered output bytes per execution; non-positive disables.
	MaxBytes int64
	// Timeout caps wall-clock time per execution; non-positive disables.
	Timeout time.Duration
}

// IsBudgetExceeded reports whether err aborts a render on budget grounds.
func IsBudgetExceeded(err error) bool {
	var exceeded *budgetExceededError
	return errors.As(err, &exceeded)
}

// NewRenderBudget assembles a render budget from its legs.
func NewRenderBudget(
	maxSteps int64,
	maxBytes int64,
	timeout time.Duration,
) RenderBudget {
	return RenderBudget{
		MaxSteps: maxSteps,
		MaxBytes: maxBytes,
		Timeout:  timeout,
	}
}
