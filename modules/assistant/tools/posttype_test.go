package tools_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
	"github.com/aristorinjuang/lesstruct/modules/assistant/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var errPostTypeStubNotFound = &assistantdomain.ValidationError{Message: "post type not found"}

// stubPostTypePort is an in-memory PostTypePort for the post type tool
// tests: the tools' own logic (diffs, refusals, fingerprints) runs
// against it, while the domain refusals stay the adapter's job.
type stubPostTypePort struct {
	types             map[string]tools.PostTypeInfo
	counts            map[string]int
	fieldCounts       map[string]int
	listErr           error
	getErr            error
	countErr          error
	fieldCountErr     error
	validateCreateErr error
	validateUpdateErr error
	validateDeleteErr error
	createErr         error
	updateErr         error
	deleteErr         error

	created []tools.PostTypeInfo
	updated []tools.PostTypeInfo
	deleted []string
}

func newStubPostTypePort() *stubPostTypePort {
	return &stubPostTypePort{
		types:       map[string]tools.PostTypeInfo{},
		counts:      map[string]int{},
		fieldCounts: map[string]int{},
	}
}

func (s *stubPostTypePort) List(_ context.Context) ([]tools.PostTypeInfo, error) {
	if s.listErr != nil {
		return nil, s.listErr
	}
	out := make([]tools.PostTypeInfo, 0, len(s.types))
	for _, info := range s.types {
		out = append(out, info)
	}
	return out, nil
}

func (s *stubPostTypePort) Get(_ context.Context, slug string) (tools.PostTypeInfo, error) {
	if s.getErr != nil {
		return tools.PostTypeInfo{}, s.getErr
	}
	info, ok := s.types[slug]
	if !ok {
		return tools.PostTypeInfo{}, errPostTypeStubNotFound
	}
	return info, nil
}

func (s *stubPostTypePort) CountByPostType(_ context.Context, slug string) (int, error) {
	if s.countErr != nil {
		return 0, s.countErr
	}
	return s.counts[slug], nil
}

func (s *stubPostTypePort) CountFieldValues(_ context.Context, slug string) (map[string]int, error) {
	if s.fieldCountErr != nil {
		return nil, s.fieldCountErr
	}
	counts := map[string]int{}
	for key, count := range s.fieldCounts {
		if field, ok := strings.CutPrefix(key, slug+"\x00"); ok {
			counts[field] = count
		}
	}
	return counts, nil
}

func (s *stubPostTypePort) ValidateCreate(_ context.Context, _ tools.PostTypeInfo) error {
	return s.validateCreateErr
}

func (s *stubPostTypePort) ValidateUpdate(_ context.Context, _ string, _ tools.PostTypeInfo) error {
	return s.validateUpdateErr
}

func (s *stubPostTypePort) ValidateDelete(_ context.Context, _ string) error {
	return s.validateDeleteErr
}

func (s *stubPostTypePort) Create(_ context.Context, info tools.PostTypeInfo) (tools.PostTypeInfo, error) {
	if s.createErr != nil {
		return tools.PostTypeInfo{}, s.createErr
	}
	info.Source = "runtime"
	s.types[info.Slug] = info
	s.created = append(s.created, info)
	return info, nil
}

func (s *stubPostTypePort) Update(_ context.Context, slug string, info tools.PostTypeInfo) (tools.PostTypeInfo, error) {
	if s.updateErr != nil {
		return tools.PostTypeInfo{}, s.updateErr
	}
	info.Slug = slug
	info.Source = "runtime"
	s.types[slug] = info
	s.updated = append(s.updated, info)
	return info, nil
}

func (s *stubPostTypePort) Delete(_ context.Context, slug string) error {
	if s.deleteErr != nil {
		return s.deleteErr
	}
	s.deleted = append(s.deleted, slug)
	delete(s.types, slug)
	return nil
}

func postTypeCatalog(stub *stubPostTypePort) *tools.Registry {
	return tools.NewCatalog(tools.Deps{PostTypes: stub})
}

// recipeInfo is the stored runtime type the update and delete tests
// start from.
func recipeInfo() tools.PostTypeInfo {
	return tools.PostTypeInfo{
		Name:     "Recipe",
		Slug:     "recipe",
		Supports: []string{"title", "content"},
		Fields: []tools.FieldInfo{
			{Name: "Price", Slug: "price", Type: "text"},
			{Name: "Servings", Slug: "servings", Type: "number"},
		},
		Source: "runtime",
	}
}

// noteInfo is a fieldless stored runtime type: undoing an update
// that added its first field must restore the empty lists.
func noteInfo() tools.PostTypeInfo {
	return tools.PostTypeInfo{
		Name:     "Note",
		Slug:     "note",
		Supports: []string{"title", "content"},
		Source:   "runtime",
	}
}

const recipeCreateArgs = `{"name":"Recipe","slug":"recipe","supports":["title","content"],"fields":[{"name":"Price","slug":"price","type":"number","required":true},{"name":"Category","slug":"category","type":"select","options":["Pastry","Bread"]}]}`

func TestPostTypeReadTools(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(stub *stubPostTypePort)
		run     func(t *testing.T, reg *tools.Registry)
		wantErr bool
	}{
		{
			name: "success - list names each type with its fields",
			setup: func(stub *stubPostTypePort) {
				stub.types["recipe"] = recipeInfo()
			},
			run: func(t *testing.T, reg *tools.Registry) {
				raw, err := reg.RunRead(context.Background(), actor(), "posttype.list", json.RawMessage(`{}`))
				require.NoError(t, err)
				assert.Contains(t, string(raw), `"slug":"recipe"`)
				assert.Contains(t, string(raw), `"slug":"servings"`)
				assert.Contains(t, string(raw), `"type":"number"`)
				assert.NotContains(t, string(raw), "[truncated")
			},
		},
		{
			name: "success - oversized list carries a truncation marker inside the budget",
			setup: func(stub *stubPostTypePort) {
				for i := range 20 {
					slug := "type" + string(rune('a'+i))
					stub.types[slug] = tools.PostTypeInfo{
						Name:        slug,
						Slug:        slug,
						Description: strings.Repeat("x", 500),
						Supports:    []string{"title"},
						Source:      "config",
					}
				}
			},
			run: func(t *testing.T, reg *tools.Registry) {
				raw, err := reg.RunRead(context.Background(), actor(), "posttype.list", json.RawMessage(`{}`))
				require.NoError(t, err)
				assert.Contains(t, string(raw), "[truncated:")
				assert.LessOrEqual(t, len([]rune(string(raw))), 6000)
			},
		},
		{
			name: "success - get returns one type",
			setup: func(stub *stubPostTypePort) {
				stub.types["recipe"] = recipeInfo()
			},
			run: func(t *testing.T, reg *tools.Registry) {
				raw, err := reg.RunRead(context.Background(), actor(), "posttype.get", json.RawMessage(`{"slug":"recipe"}`))
				require.NoError(t, err)
				assert.Contains(t, string(raw), `"slug":"price"`)
			},
		},
		{
			name:    "error - get unknown slug",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry) {
				_, err := reg.RunRead(context.Background(), actor(), "posttype.get", json.RawMessage(`{"slug":"ghost"}`))
				require.Error(t, err)
			},
		},
		{
			name:    "error - get without slug",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry) {
				_, err := reg.RunRead(context.Background(), actor(), "posttype.get", json.RawMessage(`{}`))
				require.Error(t, err)
			},
		},
		{
			name:    "error - list refuses unknown arguments",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry) {
				_, err := reg.RunRead(context.Background(), actor(), "posttype.list", json.RawMessage(`{"slug":"recipe"}`))
				require.Error(t, err)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := newStubPostTypePort()
			if tt.setup != nil {
				tt.setup(stub)
			}
			tt.run(t, postTypeCatalog(stub))
		})
	}
}

func TestPostTypeCreateTool(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(stub *stubPostTypePort)
		run     func(t *testing.T, reg *tools.Registry, stub *stubPostTypePort)
		wantErr bool
	}{
		{
			name: "success - plan apply undo and stale fingerprint",
			run: func(t *testing.T, reg *tools.Registry, stub *stubPostTypePort) {
				args := json.RawMessage(recipeCreateArgs)
				plan, err := reg.PlanChange(context.Background(), actor(), "posttype.create", args)
				require.NoError(t, err)
				assert.Equal(t, assistantdomain.RiskLow, plan.Risk)
				assert.Contains(t, string(plan.Changes), "add_field")
				assert.Contains(t, string(plan.Changes), `"type":"number"`)
				assert.NotContains(t, string(plan.Changes), `"attribute":"supports"`)
				assert.NotContains(t, string(plan.Changes), `"attribute":"hidden"`)
				assert.Contains(t, string(plan.Preview), `"slug":"category"`)

				proposal := assistantdomain.Proposal{Kind: "posttype.create", Arguments: args, Fingerprint: plan.Fingerprint, Undo: plan.Undo}
				current, err := reg.CurrentFingerprint(context.Background(), actor(), proposal)
				require.NoError(t, err)
				assert.Equal(t, plan.Fingerprint, current)

				outcome, err := reg.ApplyChange(context.Background(), actor(), proposal)
				require.NoError(t, err)
				require.Len(t, stub.created, 1)
				assert.Equal(t, "runtime", stub.created[0].Source)

				// A created slug makes the absent-fingerprint stale.
				stale, err := reg.CurrentFingerprint(context.Background(), actor(), proposal)
				require.NoError(t, err)
				assert.NotEqual(t, plan.Fingerprint, stale)

				_, err = reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{
					Kind: "posttype.create", Arguments: args, Result: outcome.Result, Undo: outcome.Undo,
				})
				require.NoError(t, err)
				assert.Equal(t, []string{"recipe"}, stub.deleted)
			},
		},
		{
			name: "success - plan lists non-default supports and hidden on create",
			run: func(t *testing.T, reg *tools.Registry, _ *stubPostTypePort) {
				args := json.RawMessage(`{"name":"Secret Recipe","slug":"secret-recipe","supports":["title","tags"],"hidden":true,"fields":[{"name":"Price","slug":"price","type":"number"}]}`)
				plan, err := reg.PlanChange(context.Background(), actor(), "posttype.create", args)
				require.NoError(t, err)
				assert.Contains(t, string(plan.Changes), `"attribute":"supports"`)
				assert.Contains(t, string(plan.Changes), `"to":["title","tags"]`)
				assert.Contains(t, string(plan.Changes), `"attribute":"hidden"`)
				assert.Contains(t, string(plan.Changes), `"to":true`)
				assert.Contains(t, string(plan.Changes), `"action":"create_post_type","attribute":"supports"`)
				assert.NotContains(t, string(plan.Changes), "update_post_type")
			},
		},
		{
			name: "error - plan refuses an existing slug",
			setup: func(stub *stubPostTypePort) {
				stub.types["recipe"] = recipeInfo()
			},
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPostTypePort) {
				_, err := reg.PlanChange(context.Background(), actor(), "posttype.create", json.RawMessage(recipeCreateArgs))
				require.Error(t, err)
				assert.Contains(t, err.Error(), "already exists")
			},
		},
		{
			name: "error - plan surfaces the domain refusal",
			setup: func(stub *stubPostTypePort) {
				stub.validateCreateErr = &assistantdomain.ValidationError{Message: "post type slug \"recipe\" is reserved"}
			},
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPostTypePort) {
				_, err := reg.PlanChange(context.Background(), actor(), "posttype.create", json.RawMessage(recipeCreateArgs))
				require.Error(t, err)
				assert.Contains(t, err.Error(), "reserved")
			},
		},
		{
			name:    "error - plan without slug",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPostTypePort) {
				_, err := reg.PlanChange(context.Background(), actor(), "posttype.create", json.RawMessage(`{"name":"Recipe","supports":["title"]}`))
				require.Error(t, err)
			},
		},
		{
			name: "error - apply surfaces the create failure",
			setup: func(stub *stubPostTypePort) {
				stub.createErr = errBoom
			},
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPostTypePort) {
				proposal := assistantdomain.Proposal{Kind: "posttype.create", Arguments: json.RawMessage(recipeCreateArgs)}
				_, err := reg.ApplyChange(context.Background(), actor(), proposal)
				require.Error(t, err)
			},
		},
		{
			name:    "error - undo without a slug",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPostTypePort) {
				_, err := reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{Kind: "posttype.create"})
				require.Error(t, err)
			},
		},
		{
			name: "error - undo surfaces the delete refusal when the type now has content",
			setup: func(stub *stubPostTypePort) {
				stub.types["recipe"] = recipeInfo()
				stub.deleteErr = &assistantdomain.ValidationError{Message: "post type recipe still has 3 post(s)"}
			},
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPostTypePort) {
				_, err := reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{
					Kind:   "posttype.create",
					Result: json.RawMessage(`{"postType":"recipe"}`),
				})
				require.Error(t, err)
				assert.Contains(t, err.Error(), "still has 3 post")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := newStubPostTypePort()
			if tt.setup != nil {
				tt.setup(stub)
			}
			tt.run(t, postTypeCatalog(stub), stub)
		})
	}
}

func TestPostTypeUpdateTool(t *testing.T) {
	const updateArgs = `{"slug":"recipe","name":"Recipe","supports":["title","content"],"fields":[{"name":"Cost","slug":"price","type":"text"},{"name":"Story","slug":"story","type":"textarea"}]}`

	tests := []struct {
		name    string
		setup   func(stub *stubPostTypePort)
		args    string
		run     func(t *testing.T, reg *tools.Registry, stub *stubPostTypePort, args json.RawMessage)
		wantErr bool
	}{
		{
			name: "success - diff lists relabel add and remove, undo restores",
			setup: func(stub *stubPostTypePort) {
				stub.types["recipe"] = recipeInfo()
			},
			args: updateArgs,
			run: func(t *testing.T, reg *tools.Registry, stub *stubPostTypePort, args json.RawMessage) {
				plan, err := reg.PlanChange(context.Background(), actor(), "posttype.update", args)
				require.NoError(t, err)
				assert.Equal(t, assistantdomain.RiskMedium, plan.Risk)
				assert.Contains(t, string(plan.Changes), "relabel_field")
				assert.Contains(t, string(plan.Changes), "add_field")
				assert.Contains(t, string(plan.Changes), "remove_field")
				assert.Contains(t, string(plan.Changes), "servings")
				assert.Contains(t, plan.Summary, "Changes 3 things")

				proposal := assistantdomain.Proposal{Kind: "posttype.update", Arguments: args, Fingerprint: plan.Fingerprint, Undo: plan.Undo}
				current, err := reg.CurrentFingerprint(context.Background(), actor(), proposal)
				require.NoError(t, err)
				assert.Equal(t, plan.Fingerprint, current)

				// A changed definition makes the plan fingerprint stale.
				changed := stub.types["recipe"]
				changed.Name = "Recipe Box"
				stub.types["recipe"] = changed
				stale, err := reg.CurrentFingerprint(context.Background(), actor(), proposal)
				require.NoError(t, err)
				assert.NotEqual(t, plan.Fingerprint, stale)
				stub.types["recipe"] = recipeInfo()

				outcome, err := reg.ApplyChange(context.Background(), actor(), proposal)
				require.NoError(t, err)
				require.Len(t, stub.updated, 1)
				assert.Equal(t, "Cost", stub.updated[0].Fields[0].Name)

				_, err = reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{
					Kind: "posttype.update", Arguments: args, Result: outcome.Result, Undo: outcome.Undo,
				})
				require.NoError(t, err)
				assert.Equal(t, recipeInfo().Fields, stub.types["recipe"].Fields)
			},
		},
		{
			name: "error - removing a field with values names the count",
			setup: func(stub *stubPostTypePort) {
				stub.types["recipe"] = recipeInfo()
				stub.fieldCounts["recipe\x00servings"] = 4
			},
			args:    updateArgs,
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPostTypePort, args json.RawMessage) {
				_, err := reg.PlanChange(context.Background(), actor(), "posttype.update", args)
				require.Error(t, err)
				assert.Contains(t, err.Error(), "4 post")
			},
		},
		{
			name: "error - retyping a field with values names the count",
			setup: func(stub *stubPostTypePort) {
				stub.types["recipe"] = recipeInfo()
				stub.fieldCounts["recipe\x00price"] = 2
			},
			args:    `{"slug":"recipe","name":"Recipe","supports":["title"],"fields":[{"name":"Price","slug":"price","type":"number"}]}`,
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPostTypePort, args json.RawMessage) {
				_, err := reg.PlanChange(context.Background(), actor(), "posttype.update", args)
				require.Error(t, err)
				assert.Contains(t, err.Error(), "2 post")
			},
		},
		{
			name: "error - domain refusal (read-only) surfaces at plan",
			setup: func(stub *stubPostTypePort) {
				stub.types["recipe"] = recipeInfo()
				stub.validateUpdateErr = &assistantdomain.ValidationError{Message: "post type \"recipe\" is read-only"}
			},
			args:    `{"slug":"recipe","name":"Recipe","supports":["title"],"fields":[{"name":"Price","slug":"price","type":"text"}]}`,
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPostTypePort, args json.RawMessage) {
				_, err := reg.PlanChange(context.Background(), actor(), "posttype.update", args)
				require.Error(t, err)
				assert.Contains(t, err.Error(), "read-only")
			},
		},
		{
			name: "error - non-runtime type refuses as read-only before the field-value diff",
			setup: func(stub *stubPostTypePort) {
				info := recipeInfo()
				info.Source = "config"
				stub.types["recipe"] = info
				stub.fieldCounts["recipe\x00servings"] = 4
			},
			args:    updateArgs,
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPostTypePort, args json.RawMessage) {
				_, err := reg.PlanChange(context.Background(), actor(), "posttype.update", args)
				require.Error(t, err)
				assert.Contains(t, err.Error(), "runtime-created")
				assert.NotContains(t, err.Error(), "still has values")
			},
		},
		{
			name: "error - empty diff refuses instead of a confirmable proposal",
			setup: func(stub *stubPostTypePort) {
				stub.types["recipe"] = recipeInfo()
			},
			args:    `{"slug":"recipe","name":"Recipe","supports":["title","content"],"fields":[{"name":"Price","slug":"price","type":"text"},{"name":"Servings","slug":"servings","type":"number"}]}`,
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPostTypePort, args json.RawMessage) {
				_, err := reg.PlanChange(context.Background(), actor(), "posttype.update", args)
				require.Error(t, err)
				assert.Contains(t, err.Error(), "nothing to change")
			},
		},
		{
			name: "success - one change is worded in the singular with an attribute row",
			setup: func(stub *stubPostTypePort) {
				stub.types["recipe"] = recipeInfo()
			},
			args: `{"slug":"recipe","name":"Recipe Box","supports":["title","content"],"fields":[{"name":"Price","slug":"price","type":"text"},{"name":"Servings","slug":"servings","type":"number"}]}`,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPostTypePort, args json.RawMessage) {
				plan, err := reg.PlanChange(context.Background(), actor(), "posttype.update", args)
				require.NoError(t, err)
				assert.Contains(t, plan.Summary, "Changes 1 thing in Recipe")
				assert.Contains(t, string(plan.Changes), `"attribute":"name"`)
			},
		},
		{
			name:    "error - unknown type",
			args:    updateArgs,
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPostTypePort, args json.RawMessage) {
				_, err := reg.PlanChange(context.Background(), actor(), "posttype.update", args)
				require.Error(t, err)
			},
		},
		{
			name: "error - undo without stored definition",
			setup: func(stub *stubPostTypePort) {
				stub.types["recipe"] = recipeInfo()
			},
			args:    updateArgs,
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPostTypePort, args json.RawMessage) {
				_, err := reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{
					Kind: "posttype.update", Arguments: args,
				})
				require.Error(t, err)
			},
		},
		{
			name: "error - undo with malformed stored definition",
			setup: func(stub *stubPostTypePort) {
				stub.types["recipe"] = recipeInfo()
			},
			args:    updateArgs,
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPostTypePort, args json.RawMessage) {
				_, err := reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{
					Kind: "posttype.update", Arguments: args, Undo: json.RawMessage(`{"slug":`),
				})
				require.Error(t, err)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := newStubPostTypePort()
			if tt.setup != nil {
				tt.setup(stub)
			}
			tt.run(t, postTypeCatalog(stub), stub, json.RawMessage(tt.args))
		})
	}
}

func TestPostTypeDeleteTool(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(stub *stubPostTypePort)
		run     func(t *testing.T, reg *tools.Registry, stub *stubPostTypePort)
		wantErr bool
	}{
		{
			name: "success - plan names the zero count, apply deletes, undo refuses",
			setup: func(stub *stubPostTypePort) {
				stub.types["recipe"] = recipeInfo()
			},
			run: func(t *testing.T, reg *tools.Registry, stub *stubPostTypePort) {
				args := json.RawMessage(`{"slug":"recipe"}`)
				plan, err := reg.PlanChange(context.Background(), actor(), "posttype.delete", args)
				require.NoError(t, err)
				assert.Equal(t, assistantdomain.RiskHigh, plan.Risk)
				assert.Contains(t, plan.Summary, "No posts use it yet")
				assert.Contains(t, string(plan.Changes), "delete_post_type")

				proposal := assistantdomain.Proposal{Kind: "posttype.delete", Arguments: args, Fingerprint: plan.Fingerprint}
				current, err := reg.CurrentFingerprint(context.Background(), actor(), proposal)
				require.NoError(t, err)
				assert.Equal(t, plan.Fingerprint, current)

				// A changed definition makes the plan fingerprint stale.
				changed := stub.types["recipe"]
				changed.Name = "Recipe Box"
				stub.types["recipe"] = changed
				stale, err := reg.CurrentFingerprint(context.Background(), actor(), proposal)
				require.NoError(t, err)
				assert.NotEqual(t, plan.Fingerprint, stale)
				stub.types["recipe"] = recipeInfo()

				// Posts added after the plan also make it stale.
				stub.counts["recipe"] = 2
				staleByCount, err := reg.CurrentFingerprint(context.Background(), actor(), proposal)
				require.NoError(t, err)
				assert.NotEqual(t, plan.Fingerprint, staleByCount)
				delete(stub.counts, "recipe")

				outcome, err := reg.ApplyChange(context.Background(), actor(), proposal)
				require.NoError(t, err)
				assert.Equal(t, []string{"recipe"}, stub.deleted)
				assert.Empty(t, outcome.Undo)

				_, err = reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{
					Kind: "posttype.delete", Arguments: args, Result: outcome.Result,
				})
				require.Error(t, err)
			},
		},
		{
			name: "error - plan refuses while posts exist",
			setup: func(stub *stubPostTypePort) {
				stub.types["recipe"] = recipeInfo()
				stub.counts["recipe"] = 5
			},
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPostTypePort) {
				_, err := reg.PlanChange(context.Background(), actor(), "posttype.delete", json.RawMessage(`{"slug":"recipe"}`))
				require.Error(t, err)
				assert.Contains(t, err.Error(), "5 post")
			},
		},
		{
			name: "error - plan refuses a non-runtime type",
			setup: func(stub *stubPostTypePort) {
				info := recipeInfo()
				info.Source = "config"
				stub.types["recipe"] = info
			},
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPostTypePort) {
				_, err := reg.PlanChange(context.Background(), actor(), "posttype.delete", json.RawMessage(`{"slug":"recipe"}`))
				require.Error(t, err)
				assert.Contains(t, err.Error(), "runtime-created")
			},
		},
		{
			name: "error - apply surfaces the delete failure",
			setup: func(stub *stubPostTypePort) {
				stub.types["recipe"] = recipeInfo()
				stub.deleteErr = errBoom
			},
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPostTypePort) {
				proposal := assistantdomain.Proposal{Kind: "posttype.delete", Arguments: json.RawMessage(`{"slug":"recipe"}`)}
				_, err := reg.ApplyChange(context.Background(), actor(), proposal)
				require.Error(t, err)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := newStubPostTypePort()
			if tt.setup != nil {
				tt.setup(stub)
			}
			tt.run(t, postTypeCatalog(stub), stub)
		})
	}
}

func TestPostTypeToolErrorPaths(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(stub *stubPostTypePort)
		run     func(t *testing.T, reg *tools.Registry, stub *stubPostTypePort)
		wantErr bool
	}{
		{
			name: "error - list failure surfaces on the read",
			setup: func(stub *stubPostTypePort) {
				stub.listErr = errBoom
			},
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPostTypePort) {
				_, err := reg.RunRead(context.Background(), actor(), "posttype.list", json.RawMessage(`{}`))
				require.Error(t, err)
			},
		},
		{
			name: "error - create plan surfaces a list failure",
			setup: func(stub *stubPostTypePort) {
				stub.listErr = errBoom
			},
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPostTypePort) {
				_, err := reg.PlanChange(context.Background(), actor(), "posttype.create", json.RawMessage(recipeCreateArgs))
				require.Error(t, err)
			},
		},
		{
			name: "error - create fingerprint surfaces a get failure after the slug appears",
			setup: func(stub *stubPostTypePort) {
				stub.types["recipe"] = recipeInfo()
				stub.getErr = errBoom
			},
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPostTypePort) {
				proposal := assistantdomain.Proposal{Kind: "posttype.create", Arguments: json.RawMessage(recipeCreateArgs)}
				_, err := reg.CurrentFingerprint(context.Background(), actor(), proposal)
				require.Error(t, err)
			},
		},
		{
			name: "success - update fingerprint of a vanished type is the absent marker",
			run: func(t *testing.T, reg *tools.Registry, _ *stubPostTypePort) {
				proposal := assistantdomain.Proposal{Kind: "posttype.update", Arguments: json.RawMessage(recipeCreateArgs)}
				fingerprint, err := reg.CurrentFingerprint(context.Background(), actor(), proposal)
				require.NoError(t, err)
				assert.Contains(t, fingerprint, "posttype:recipe:")
			},
		},
		{
			name: "success - delete fingerprint of a vanished type is the absent marker",
			run: func(t *testing.T, reg *tools.Registry, _ *stubPostTypePort) {
				proposal := assistantdomain.Proposal{Kind: "posttype.delete", Arguments: json.RawMessage(`{"slug":"recipe"}`)}
				fingerprint, err := reg.CurrentFingerprint(context.Background(), actor(), proposal)
				require.NoError(t, err)
				assert.Contains(t, fingerprint, "posttype:recipe:")
			},
		},
		{
			name:    "error - delete fingerprint surfaces a count failure",
			wantErr: true,
			setup: func(stub *stubPostTypePort) {
				stub.types["recipe"] = recipeInfo()
				stub.countErr = errBoom
			},
			run: func(t *testing.T, reg *tools.Registry, _ *stubPostTypePort) {
				proposal := assistantdomain.Proposal{Kind: "posttype.delete", Arguments: json.RawMessage(`{"slug":"recipe"}`)}
				_, err := reg.CurrentFingerprint(context.Background(), actor(), proposal)
				require.Error(t, err)
			},
		},
		{
			name: "error - update plan surfaces a field-count failure",
			setup: func(stub *stubPostTypePort) {
				stub.types["recipe"] = recipeInfo()
				stub.fieldCountErr = errBoom
			},
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPostTypePort) {
				_, err := reg.PlanChange(context.Background(), actor(), "posttype.update", json.RawMessage(
					`{"slug":"recipe","name":"Recipe","supports":["title"],"fields":[{"name":"Price","slug":"price","type":"number"}]}`,
				))
				require.Error(t, err)
			},
		},
		{
			name: "success - description change is listed in the diff",
			setup: func(stub *stubPostTypePort) {
				stub.types["recipe"] = recipeInfo()
			},
			run: func(t *testing.T, reg *tools.Registry, _ *stubPostTypePort) {
				plan, err := reg.PlanChange(context.Background(), actor(), "posttype.update", json.RawMessage(
					`{"slug":"recipe","name":"Recipe","description":"New words","supports":["title"],"fields":[{"name":"Price","slug":"price","type":"text"},{"name":"Servings","slug":"servings","type":"number"}]}`,
				))
				require.NoError(t, err)
				assert.Contains(t, string(plan.Changes), "New words")
			},
		},
		{
			name: "error - delete plan surfaces a count failure",
			setup: func(stub *stubPostTypePort) {
				stub.types["recipe"] = recipeInfo()
				stub.countErr = errBoom
			},
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPostTypePort) {
				_, err := reg.PlanChange(context.Background(), actor(), "posttype.delete", json.RawMessage(`{"slug":"recipe"}`))
				require.Error(t, err)
			},
		},
		{
			name:    "error - malformed apply arguments",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPostTypePort) {
				for _, kind := range []string{"posttype.create", "posttype.update", "posttype.delete"} {
					_, err := reg.ApplyChange(context.Background(), actor(), assistantdomain.Proposal{
						Kind:      kind,
						Arguments: json.RawMessage(`{"slug":`),
					})
					require.Error(t, err, kind)
				}
			},
		},
		{
			name: "success - create undo falls back to the undo payload slug",
			setup: func(stub *stubPostTypePort) {
				stub.types["recipe"] = recipeInfo()
			},
			run: func(t *testing.T, reg *tools.Registry, stub *stubPostTypePort) {
				_, err := reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{
					Kind: "posttype.create",
					Undo: json.RawMessage(`{"postType":"recipe"}`),
				})
				require.NoError(t, err)
				assert.Equal(t, []string{"recipe"}, stub.deleted)
			},
		},
		{
			name: "error - update apply surfaces the update failure",
			setup: func(stub *stubPostTypePort) {
				stub.types["recipe"] = recipeInfo()
				stub.updateErr = errBoom
			},
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPostTypePort) {
				_, err := reg.ApplyChange(context.Background(), actor(), assistantdomain.Proposal{
					Kind:      "posttype.update",
					Arguments: json.RawMessage(`{"slug":"recipe","name":"Recipe","supports":["title"]}`),
				})
				require.Error(t, err)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := newStubPostTypePort()
			if tt.setup != nil {
				tt.setup(stub)
			}
			tt.run(t, postTypeCatalog(stub), stub)
		})
	}
}

func TestPostTypeUpdateToolAttributeDiff(t *testing.T) {
	const args = `{"slug":"recipe","name":"Recipe","name_id":"Resep Baru","description_id":"Baru","supports":["title"],"hidden":true,"fields":[{"name":"Price","slug":"price","type":"number","required":true,"min":2,"max":20},{"name":"Category","slug":"category","type":"select","options":["Pastry","Bread","Cake"]},{"name":"Prep","slug":"prep","type":"text","maxLength":200},{"name":"Steps","slug":"steps","type":"list","maxItems":9}]}`

	tests := []struct {
		name    string
		setup   func(stub *stubPostTypePort)
		args    string
		run     func(t *testing.T, reg *tools.Registry, args json.RawMessage)
		wantErr bool
	}{
		{
			name: "success - every changed attribute is listed",
			setup: func(stub *stubPostTypePort) {
				min := 1.0
				max := 10.0
				maxLength := 100
				maxItems := 5
				info := recipeInfo()
				info.NameID = "Resep"
				info.DescriptionID = "Lama"
				info.Supports = []string{"title", "content", "tags"}
				info.Fields = []tools.FieldInfo{
					{Name: "Price", Slug: "price", Type: "number", Min: &min, Max: &max},
					{Name: "Category", Slug: "category", Type: "select", Options: []string{"Pastry", "Bread"}},
					{Name: "Prep", Slug: "prep", Type: "text", MaxLength: &maxLength},
					{Name: "Steps", Slug: "steps", Type: "list", MaxItems: &maxItems},
				}
				stub.types["recipe"] = info
			},
			args: args,
			run: func(t *testing.T, reg *tools.Registry, args json.RawMessage) {
				plan, err := reg.PlanChange(context.Background(), actor(), "posttype.update", args)
				require.NoError(t, err)
				changes := string(plan.Changes)
				for _, want := range []string{
					"update_post_type", `"attribute":"name_id"`, `"attribute":"description_id"`,
					`"attribute":"supports"`, `"attribute":"hidden"`,
					"update_field", `"attribute":"required"`, `"attribute":"options"`,
					`"attribute":"min"`, `"attribute":"max"`, `"attribute":"maxLength"`, `"attribute":"maxItems"`,
				} {
					assert.Contains(t, changes, want)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := newStubPostTypePort()
			if tt.setup != nil {
				tt.setup(stub)
			}
			tt.run(t, postTypeCatalog(stub), json.RawMessage(tt.args))
		})
	}
}

func TestPostTypeUpdateToolSystemFieldsAndCounts(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(stub *stubPostTypePort)
		args    string
		want    []string
		notWant []string
		wantErr bool
	}{
		{
			name: "success - omitted system fields are kept, not diffed as removed",
			setup: func(stub *stubPostTypePort) {
				info := recipeInfo()
				info.SystemFields = []tools.FieldInfo{
					{Name: "Internal note", Slug: "internal_note", Type: "text"},
				}
				stub.types["recipe"] = info
				stub.fieldCounts["recipe\x00internal_note"] = 5
			},
			args:    `{"slug":"recipe","name":"Recipe","supports":["title","content"],"fields":[{"name":"Cost","slug":"price","type":"text"},{"name":"Servings","slug":"servings","type":"number"}]}`,
			notWant: []string{"remove_field", "internal_note"},
		},
		{
			name: "success - omitted fields are kept, not diffed as removed",
			setup: func(stub *stubPostTypePort) {
				stub.types["recipe"] = recipeInfo()
				stub.fieldCounts["recipe\x00price"] = 2
				stub.fieldCounts["recipe\x00servings"] = 3
			},
			args:    `{"slug":"recipe","name":"Recipe Box","supports":["title","content"]}`,
			want:    []string{"update_post_type"},
			notWant: []string{"remove_field", "price", "servings"},
		},
		{
			name: "success - explicit empty system fields still remove them",
			setup: func(stub *stubPostTypePort) {
				info := recipeInfo()
				info.SystemFields = []tools.FieldInfo{
					{Name: "Internal note", Slug: "internal_note", Type: "text"},
				}
				stub.types["recipe"] = info
			},
			args: `{"slug":"recipe","name":"Recipe","supports":["title","content"],"systemFields":[],"fields":[{"name":"Price","slug":"price","type":"text"},{"name":"Servings","slug":"servings","type":"number"}]}`,
			want: []string{"remove_field", "internal_note"},
		},
		{
			name: "success - retype and removal share one field count scan",
			setup: func(stub *stubPostTypePort) {
				stub.types["recipe"] = recipeInfo()
			},
			args: `{"slug":"recipe","name":"Recipe","supports":["title","content"],"fields":[{"name":"Price","slug":"price","type":"number"}]}`,
			want: []string{"retype_field", "remove_field", "servings"},
		},
		{
			name: "success - moving a field to systemFields is listed, not a silent no-op",
			setup: func(stub *stubPostTypePort) {
				stub.types["recipe"] = recipeInfo()
			},
			args:    `{"slug":"recipe","name":"Recipe","supports":["title","content"],"fields":[{"name":"Servings","slug":"servings","type":"number"}],"systemFields":[{"name":"Price","slug":"price","type":"text"}]}`,
			want:    []string{"move_field", `"field":"price"`, `"from":"fields"`, `"to":"systemFields"`},
			notWant: []string{"remove_field", "add_field"},
		},
		{
			name: "success - moving a system field into fields is listed",
			setup: func(stub *stubPostTypePort) {
				info := recipeInfo()
				info.SystemFields = []tools.FieldInfo{
					{Name: "Internal note", Slug: "internal_note", Type: "text"},
				}
				stub.types["recipe"] = info
			},
			args:    `{"slug":"recipe","name":"Recipe","supports":["title","content"],"fields":[{"name":"Price","slug":"price","type":"text"},{"name":"Servings","slug":"servings","type":"number"},{"name":"Internal note","slug":"internal_note","type":"text"}],"systemFields":[]}`,
			want:    []string{"move_field", `"field":"internal_note"`, `"from":"systemFields"`, `"to":"fields"`},
			notWant: []string{"remove_field", "add_field"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := newStubPostTypePort()
			tt.setup(stub)
			plan, err := postTypeCatalog(stub).PlanChange(context.Background(), actor(), "posttype.update", json.RawMessage(tt.args))
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			for _, want := range tt.want {
				assert.Contains(t, string(plan.Changes), want)
			}
			for _, notWant := range tt.notWant {
				assert.NotContains(t, string(plan.Changes), notWant)
			}
		})
	}
}

func TestPostTypeUpdateUndoRestoresEmptyFieldLists(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(stub *stubPostTypePort)
		run     func(t *testing.T, reg *tools.Registry, stub *stubPostTypePort)
		wantErr bool
	}{
		{
			name: "success - undoing the first added field removes it",
			setup: func(stub *stubPostTypePort) {
				stub.types["note"] = noteInfo()
			},
			run: func(t *testing.T, reg *tools.Registry, stub *stubPostTypePort) {
				args := json.RawMessage(`{"slug":"note","name":"Note","supports":["title","content"],"fields":[{"name":"Body","slug":"body","type":"text"}]}`)
				plan, err := reg.PlanChange(context.Background(), actor(), "posttype.update", args)
				require.NoError(t, err)

				proposal := assistantdomain.Proposal{
					Kind:        "posttype.update",
					Arguments:   args,
					Fingerprint: plan.Fingerprint,
					Undo:        plan.Undo,
				}
				outcome, err := reg.ApplyChange(context.Background(), actor(), proposal)
				require.NoError(t, err)
				require.Len(t, stub.types["note"].Fields, 1)

				_, err = reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{
					Kind:      "posttype.update",
					Arguments: args,
					Result:    outcome.Result,
					Undo:      outcome.Undo,
				})
				require.NoError(t, err)
				assert.Empty(t, stub.types["note"].Fields)
				assert.NotNil(t, stub.types["note"].Fields)
				assert.Empty(t, stub.types["note"].SystemFields)
				assert.NotNil(t, stub.types["note"].SystemFields)
			},
		},
		{
			name: "success - undoing the first added system field removes it",
			setup: func(stub *stubPostTypePort) {
				stub.types["note"] = noteInfo()
			},
			run: func(t *testing.T, reg *tools.Registry, stub *stubPostTypePort) {
				args := json.RawMessage(`{"slug":"note","name":"Note","supports":["title","content"],"systemFields":[{"name":"Internal note","slug":"internal_note","type":"text"}]}`)
				plan, err := reg.PlanChange(context.Background(), actor(), "posttype.update", args)
				require.NoError(t, err)

				proposal := assistantdomain.Proposal{
					Kind:        "posttype.update",
					Arguments:   args,
					Fingerprint: plan.Fingerprint,
					Undo:        plan.Undo,
				}
				outcome, err := reg.ApplyChange(context.Background(), actor(), proposal)
				require.NoError(t, err)
				require.Len(t, stub.types["note"].SystemFields, 1)

				_, err = reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{
					Kind:      "posttype.update",
					Arguments: args,
					Result:    outcome.Result,
					Undo:      outcome.Undo,
				})
				require.NoError(t, err)
				assert.Empty(t, stub.types["note"].SystemFields)
				assert.NotNil(t, stub.types["note"].SystemFields)
			},
		},
		{
			name: "success - undo payload without field keys removes both lists",
			setup: func(stub *stubPostTypePort) {
				info := noteInfo()
				info.Fields = []tools.FieldInfo{
					{Name: "Body", Slug: "body", Type: "text"},
				}
				info.SystemFields = []tools.FieldInfo{
					{Name: "Internal note", Slug: "internal_note", Type: "text"},
				}
				stub.types["note"] = info
			},
			run: func(t *testing.T, reg *tools.Registry, stub *stubPostTypePort) {
				_, err := reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{
					Kind: "posttype.update",
					Undo: json.RawMessage(`{"name":"Note","slug":"note","supports":["title","content"],"source":"runtime"}`),
				})
				require.NoError(t, err)
				assert.Empty(t, stub.types["note"].Fields)
				assert.NotNil(t, stub.types["note"].Fields)
				assert.Empty(t, stub.types["note"].SystemFields)
				assert.NotNil(t, stub.types["note"].SystemFields)
			},
		},
		{
			name: "error - undo surfaces the refusal when restoring would drop a filled field",
			setup: func(stub *stubPostTypePort) {
				stub.types["note"] = noteInfo()
				stub.updateErr = &assistantdomain.ValidationError{Message: "field body still has values on 2 post(s); it cannot be removed"}
			},
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPostTypePort) {
				_, err := reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{
					Kind: "posttype.update",
					Undo: json.RawMessage(`{"name":"Note","slug":"note","supports":["title","content"],"source":"runtime"}`),
				})
				require.Error(t, err)
				assert.Contains(t, err.Error(), "still has values on 2 post")
			},
		},
		{
			name: "success - undo payload with null field lists removes both lists",
			setup: func(stub *stubPostTypePort) {
				info := noteInfo()
				info.Fields = []tools.FieldInfo{
					{Name: "Body", Slug: "body", Type: "text"},
				}
				info.SystemFields = []tools.FieldInfo{
					{Name: "Internal note", Slug: "internal_note", Type: "text"},
				}
				stub.types["note"] = info
			},
			run: func(t *testing.T, reg *tools.Registry, stub *stubPostTypePort) {
				_, err := reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{
					Kind: "posttype.update",
					Undo: json.RawMessage(`{"name":"Note","slug":"note","supports":["title","content"],"fields":null,"systemFields":null,"source":"runtime"}`),
				})
				require.NoError(t, err)
				assert.Empty(t, stub.types["note"].Fields)
				assert.NotNil(t, stub.types["note"].Fields)
				assert.Empty(t, stub.types["note"].SystemFields)
				assert.NotNil(t, stub.types["note"].SystemFields)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := newStubPostTypePort()
			if tt.setup != nil {
				tt.setup(stub)
			}
			tt.run(t, postTypeCatalog(stub), stub)
		})
	}
}

func TestPostTypeDeleteToolValidateDelete(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(stub *stubPostTypePort)
		run     func(t *testing.T, reg *tools.Registry)
		wantErr bool
	}{
		{
			name: "error - plan refuses a type configuration still names",
			setup: func(stub *stubPostTypePort) {
				stub.types["recipe"] = recipeInfo()
				stub.validateDeleteErr = &assistantdomain.ValidationError{
					Message: "post type recipe is referenced by [reactions]; remove those references from config.toml before deleting it",
				}
			},
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry) {
				_, err := reg.PlanChange(context.Background(), actor(), "posttype.delete", json.RawMessage(`{"slug":"recipe"}`))
				require.Error(t, err)
				assert.Contains(t, err.Error(), "referenced by [reactions]")
			},
		},
		{
			name: "success - plan proceeds when delete validation passes",
			setup: func(stub *stubPostTypePort) {
				stub.types["recipe"] = recipeInfo()
			},
			run: func(t *testing.T, reg *tools.Registry) {
				plan, err := reg.PlanChange(context.Background(), actor(), "posttype.delete", json.RawMessage(`{"slug":"recipe"}`))
				require.NoError(t, err)
				assert.Contains(t, plan.Summary, "No posts use it yet")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := newStubPostTypePort()
			tt.setup(stub)
			tt.run(t, postTypeCatalog(stub))
		})
	}
}

func TestPostTypeUpdateToolOmittedFieldsCarryForward(t *testing.T) {
	setup := func(stub *stubPostTypePort) {
		info := recipeInfo()
		info.Description = "Old words"
		info.NameID = "Resep"
		info.DescriptionID = "Kata lama"
		info.Hidden = true
		stub.types["recipe"] = info
	}

	tests := []struct {
		name    string
		setup   func(stub *stubPostTypePort)
		args    string
		run     func(t *testing.T, reg *tools.Registry, stub *stubPostTypePort, args json.RawMessage)
		wantErr bool
	}{
		{
			name:  "success - omitted description and hidden carry forward at plan and apply",
			setup: setup,
			args:  `{"slug":"recipe","name":"Recipe Box","supports":["title","content"],"fields":[{"name":"Price","slug":"price","type":"text"},{"name":"Servings","slug":"servings","type":"number"}]}`,
			run: func(t *testing.T, reg *tools.Registry, stub *stubPostTypePort, args json.RawMessage) {
				plan, err := reg.PlanChange(context.Background(), actor(), "posttype.update", args)
				require.NoError(t, err)
				assert.Contains(t, string(plan.Changes), `"attribute":"name"`)
				assert.NotContains(t, string(plan.Changes), `"attribute":"description"`)
				assert.NotContains(t, string(plan.Changes), `"attribute":"name_id"`)
				assert.NotContains(t, string(plan.Changes), `"attribute":"description_id"`)
				assert.NotContains(t, string(plan.Changes), `"attribute":"hidden"`)

				proposal := assistantdomain.Proposal{Kind: "posttype.update", Arguments: args, Fingerprint: plan.Fingerprint, Undo: plan.Undo}
				_, err = reg.ApplyChange(context.Background(), actor(), proposal)
				require.NoError(t, err)
				require.Len(t, stub.updated, 1)
				assert.Equal(t, "Recipe Box", stub.updated[0].Name)
				assert.Equal(t, "Old words", stub.updated[0].Description)
				assert.Equal(t, "Resep", stub.updated[0].NameID)
				assert.Equal(t, "Kata lama", stub.updated[0].DescriptionID)
				assert.True(t, stub.updated[0].Hidden)
			},
			wantErr: false,
		},
		{
			name:  "success - explicit empty and false clear the stored values",
			setup: setup,
			args:  `{"slug":"recipe","name":"Recipe Box","description":"","name_id":"","description_id":"","supports":["title","content"],"fields":[{"name":"Price","slug":"price","type":"text"},{"name":"Servings","slug":"servings","type":"number"}],"systemFields":[],"hidden":false}`,
			run: func(t *testing.T, reg *tools.Registry, stub *stubPostTypePort, args json.RawMessage) {
				plan, err := reg.PlanChange(context.Background(), actor(), "posttype.update", args)
				require.NoError(t, err)
				assert.Contains(t, string(plan.Changes), `"attribute":"description"`)
				assert.Contains(t, string(plan.Changes), `"attribute":"name_id"`)
				assert.Contains(t, string(plan.Changes), `"attribute":"description_id"`)
				assert.Contains(t, string(plan.Changes), `"attribute":"hidden"`)

				proposal := assistantdomain.Proposal{Kind: "posttype.update", Arguments: args, Fingerprint: plan.Fingerprint, Undo: plan.Undo}
				_, err = reg.ApplyChange(context.Background(), actor(), proposal)
				require.NoError(t, err)
				require.Len(t, stub.updated, 1)
				assert.Empty(t, stub.updated[0].Description)
				assert.Empty(t, stub.updated[0].NameID)
				assert.Empty(t, stub.updated[0].DescriptionID)
				assert.False(t, stub.updated[0].Hidden)
			},
			wantErr: false,
		},
		{
			name: "error - apply surfaces a failure reading the type for omitted fields",
			setup: func(stub *stubPostTypePort) {
				stub.getErr = errBoom
			},
			args:    `{"slug":"recipe","name":"Recipe Box","supports":["title","content"],"fields":[{"name":"Price","slug":"price","type":"text"}]}`,
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPostTypePort, args json.RawMessage) {
				_, err := reg.ApplyChange(context.Background(), actor(), assistantdomain.Proposal{
					Kind:      "posttype.update",
					Arguments: args,
				})
				require.Error(t, err)
				assert.ErrorIs(t, err, errBoom)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := newStubPostTypePort()
			tt.setup(stub)
			tt.run(t, postTypeCatalog(stub), stub, json.RawMessage(tt.args))
		})
	}
}
