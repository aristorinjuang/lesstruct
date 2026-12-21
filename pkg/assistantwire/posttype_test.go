package assistantwire_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aristorinjuang/lesstruct/kernel/customfield"
	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
	assistanttools "github.com/aristorinjuang/lesstruct/modules/assistant/tools"
	posttype "github.com/aristorinjuang/lesstruct/modules/posttypes-basic/domain"
	"github.com/aristorinjuang/lesstruct/pkg/assistantwire"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stubPostTypeRepo is an in-memory posttype repository for the adapter
// tests.
type stubPostTypeRepo struct {
	rows map[string]posttype.PostType
}

func (s *stubPostTypeRepo) List() ([]posttype.PostType, error) {
	out := make([]posttype.PostType, 0, len(s.rows))
	for _, pt := range s.rows {
		out = append(out, pt)
	}
	return out, nil
}

func (s *stubPostTypeRepo) Save(pt posttype.PostType) error {
	s.rows[pt.Slug] = pt
	return nil
}

func (s *stubPostTypeRepo) Delete(slug string) error {
	delete(s.rows, slug)
	return nil
}

// stubPostTypeCounter is an in-memory content counter for the adapter
// tests. It satisfies both the posttypes domain's counter port and the
// assistantwire counter seam.
type stubPostTypeCounter struct {
	counts      map[string]int
	fieldCounts map[string]int
	countErr    error
	fieldErr    error
}

func (c *stubPostTypeCounter) CountByPostType(slug string) (int, error) {
	if c.countErr != nil {
		return 0, c.countErr
	}
	return c.counts[slug], nil
}

func (c *stubPostTypeCounter) CountFieldValues(slug string) (map[string]int, error) {
	if c.fieldErr != nil {
		return nil, c.fieldErr
	}
	counts := map[string]int{}
	for key, count := range c.fieldCounts {
		if field, ok := strings.CutPrefix(key, slug+"\x00"); ok {
			counts[field] = count
		}
	}
	return counts, nil
}

func newAdapterStubs() (*stubPostTypeRepo, *stubPostTypeCounter) {
	return &stubPostTypeRepo{rows: map[string]posttype.PostType{}},
		&stubPostTypeCounter{counts: map[string]int{}, fieldCounts: map[string]int{}}
}

func recipeAdapterInfo() assistanttools.PostTypeInfo {
	return assistanttools.PostTypeInfo{
		Name:     "Recipe",
		Slug:     "recipe",
		Supports: []string{"title", "content"},
		Fields: []assistanttools.FieldInfo{
			{Name: "Price", Slug: "price", Type: "number", Required: true},
		},
	}
}

func TestAssistantPostTypePortRoundTrip(t *testing.T) {
	tests := []struct {
		name string
		run  func(t *testing.T, port *assistantwire.AssistantPostTypePort, service *posttype.Service)
	}{
		{
			name: "success - create list get update delete",
			run: func(t *testing.T, port *assistantwire.AssistantPostTypePort, service *posttype.Service) {
				created, err := port.Create(context.Background(), recipeAdapterInfo())
				require.NoError(t, err)
				assert.Equal(t, "runtime", created.Source)
				assert.Equal(t, "number", created.Fields[0].Type)

				listed, err := port.List(context.Background())
				require.NoError(t, err)
				require.Len(t, listed, 5)

				got, err := port.Get(context.Background(), "recipe")
				require.NoError(t, err)
				assert.Equal(t, created, got)

				count, err := port.CountByPostType(context.Background(), "recipe")
				require.NoError(t, err)
				assert.Equal(t, 0, count)

				fieldCounts, err := port.CountFieldValues(context.Background(), "recipe")
				require.NoError(t, err)
				assert.Equal(t, 0, fieldCounts["price"])

				info := recipeAdapterInfo()
				info.Name = "Recipe Box"
				updated, err := port.Update(context.Background(), "recipe", info)
				require.NoError(t, err)
				assert.Equal(t, "Recipe Box", updated.Name)

				require.NoError(t, port.Delete(context.Background(), "recipe"))
				_, err = port.Get(context.Background(), "recipe")
				require.Error(t, err)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo, counter := newAdapterStubs()
			service := posttype.NewService(
				posttype.WithRepository(repo),
				posttype.WithContentCounter(counter),
			)
			port := assistantwire.NewAssistantPostTypePort(service, counter)
			tt.run(t, port, service)
		})
	}
}

func TestAssistantPostTypePortRefusals(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(t *testing.T, service *posttype.Service, counter *stubPostTypeCounter)
		run     func(port *assistantwire.AssistantPostTypePort) error
		wantMsg string
	}{
		{
			name: "error - create existing slug",
			setup: func(t *testing.T, service *posttype.Service, _ *stubPostTypeCounter) {
				_, err := service.Create(posttype.PostType{
					Name:     "Recipe",
					Slug:     "recipe",
					Supports: []string{"title"},
				})
				require.NoError(t, err)
			},
			run: func(port *assistantwire.AssistantPostTypePort) error {
				_, err := port.Create(context.Background(), recipeAdapterInfo())
				return err
			},
			wantMsg: "already exists",
		},
		{
			name: "error - create reserved slug",
			run: func(port *assistantwire.AssistantPostTypePort) error {
				info := recipeAdapterInfo()
				info.Slug = "admin"
				_, err := port.Create(context.Background(), info)
				return err
			},
			wantMsg: "reserved",
		},
		{
			name: "error - create invalid field type",
			run: func(port *assistantwire.AssistantPostTypePort) error {
				info := recipeAdapterInfo()
				info.Fields[0].Type = "nope"
				_, err := port.Create(context.Background(), info)
				return err
			},
			wantMsg: "field type must be one of",
		},
		{
			name: "error - update a read-only type",
			setup: func(t *testing.T, service *posttype.Service, _ *stubPostTypeCounter) {
				require.NoError(t, service.Register(posttype.PostType{
					Name:     "Config",
					Slug:     "recipe",
					Supports: []string{"title"},
					Source:   posttype.SourceConfig,
				}))
			},
			run: func(port *assistantwire.AssistantPostTypePort) error {
				_, err := port.Update(context.Background(), "recipe", recipeAdapterInfo())
				return err
			},
			wantMsg: "read-only",
		},
		{
			name: "error - delete with content carries the count",
			setup: func(t *testing.T, service *posttype.Service, counter *stubPostTypeCounter) {
				_, err := service.Create(posttype.PostType{
					Name:     "Recipe",
					Slug:     "recipe",
					Supports: []string{"title"},
				})
				require.NoError(t, err)
				counter.counts["recipe"] = 3
			},
			run: func(port *assistantwire.AssistantPostTypePort) error {
				return port.Delete(context.Background(), "recipe")
			},
			wantMsg: "3 item",
		},
		{
			name: "error - delete referenced by configuration carries the reason",
			setup: func(t *testing.T, service *posttype.Service, _ *stubPostTypeCounter) {
				_, err := service.Create(posttype.PostType{
					Name:     "Recipe",
					Slug:     "recipe",
					Supports: []string{"title"},
				})
				require.NoError(t, err)
				posttype.WithReferenceChecker(func(string) ([]string, error) {
					return []string{`[[role]] "Journalist"`}, nil
				})(service)
			},
			run: func(port *assistantwire.AssistantPostTypePort) error {
				return port.Delete(context.Background(), "recipe")
			},
			wantMsg: `referenced by [[role]] "Journalist"`,
		},
		{
			name: "error - get unknown slug",
			run: func(port *assistantwire.AssistantPostTypePort) error {
				_, err := port.Get(context.Background(), "ghost")
				return err
			},
			wantMsg: "not found",
		},
		{
			name: "error - validate update surfaces the field guard",
			setup: func(t *testing.T, service *posttype.Service, counter *stubPostTypeCounter) {
				_, err := service.Create(posttype.PostType{
					Name:     "Recipe",
					Slug:     "recipe",
					Supports: []string{"title"},
					Fields: []customfield.FieldSchema{
						{Name: "Price", Slug: "price", Type: customfield.FieldTypeText},
					},
				})
				require.NoError(t, err)
				counter.fieldCounts["recipe\x00price"] = 2
			},
			run: func(port *assistantwire.AssistantPostTypePort) error {
				info := recipeAdapterInfo()
				info.Fields = []assistanttools.FieldInfo{}
				return port.ValidateUpdate(context.Background(), "recipe", info)
			},
			wantMsg: "2 item",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo, counter := newAdapterStubs()
			service := posttype.NewService(
				posttype.WithRepository(repo),
				posttype.WithContentCounter(counter),
			)
			if tt.setup != nil {
				tt.setup(t, service, counter)
			}
			port := assistantwire.NewAssistantPostTypePort(service, counter)

			err := tt.run(port)

			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantMsg)
			assert.ErrorIs(t, err, assistantdomain.ErrInvalidRequest)
		})
	}
}

func TestAssistantPostTypePortDisabledAndCounterless(t *testing.T) {
	tests := []struct {
		name    string
		run     func(t *testing.T, port *assistantwire.AssistantPostTypePort) error
		wantMsg string
	}{
		{
			name: "error - create without a repository",
			run: func(t *testing.T, port *assistantwire.AssistantPostTypePort) error {
				_, err := port.Create(context.Background(), recipeAdapterInfo())
				require.Error(t, err)
				return err
			},
			wantMsg: "not enabled",
		},
		{
			name: "error - count without a counter",
			run: func(t *testing.T, port *assistantwire.AssistantPostTypePort) error {
				_, err := port.CountByPostType(context.Background(), "recipe")
				require.Error(t, err)
				return err
			},
			wantMsg: "not available",
		},
		{
			name: "error - field count without a counter",
			run: func(t *testing.T, port *assistantwire.AssistantPostTypePort) error {
				_, err := port.CountFieldValues(context.Background(), "recipe")
				require.Error(t, err)
				return err
			},
			wantMsg: "not available",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := posttype.NewService()
			// A nil counter, exactly as wireAssistant passes when the
			// posttypes-basic module is disabled: the port must answer
			// "not available", not panic dereferencing it.
			port := assistantwire.NewAssistantPostTypePort(service, nil)
			err := tt.run(t, port)
			assert.Contains(t, err.Error(), tt.wantMsg)
			assert.ErrorIs(t, err, assistantdomain.ErrInvalidRequest)
			var validationErr *assistantdomain.ValidationError
			assert.ErrorAs(t, err, &validationErr)
		})
	}
}

func TestAssistantPostTypePortValidateDeleteAndCountFailures(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(t *testing.T, service *posttype.Service, counter *stubPostTypeCounter)
		run     func(port *assistantwire.AssistantPostTypePort) error
		wantMsg string
	}{
		{
			name: "success - validate delete passes and keeps the type",
			setup: func(t *testing.T, service *posttype.Service, _ *stubPostTypeCounter) {
				_, err := service.Create(posttype.PostType{
					Name:     "Recipe",
					Slug:     "recipe",
					Supports: []string{"title"},
				})
				require.NoError(t, err)
			},
			run: func(port *assistantwire.AssistantPostTypePort) error {
				return port.ValidateDelete(context.Background(), "recipe")
			},
			wantMsg: "",
		},
		{
			name: "error - validate delete refuses a referenced type",
			setup: func(t *testing.T, service *posttype.Service, _ *stubPostTypeCounter) {
				_, err := service.Create(posttype.PostType{
					Name:     "Recipe",
					Slug:     "recipe",
					Supports: []string{"title"},
				})
				require.NoError(t, err)
				posttype.WithReferenceChecker(func(string) ([]string, error) {
					return []string{`[[role]] "Journalist"`}, nil
				})(service)
			},
			run: func(port *assistantwire.AssistantPostTypePort) error {
				return port.ValidateDelete(context.Background(), "recipe")
			},
			wantMsg: `referenced by [[role]] "Journalist"`,
		},
		{
			name: "error - count failure becomes the owner-safe text",
			setup: func(t *testing.T, service *posttype.Service, counter *stubPostTypeCounter) {
				_, err := service.Create(posttype.PostType{
					Name:     "Recipe",
					Slug:     "recipe",
					Supports: []string{"title"},
				})
				require.NoError(t, err)
				counter.countErr = errors.New("boom")
			},
			run: func(port *assistantwire.AssistantPostTypePort) error {
				_, err := port.CountByPostType(context.Background(), "recipe")
				return err
			},
			wantMsg: "could not count the posts for this post type; try again",
		},
		{
			name: "error - field count failure becomes the owner-safe text",
			setup: func(t *testing.T, service *posttype.Service, counter *stubPostTypeCounter) {
				_, err := service.Create(posttype.PostType{
					Name:     "Recipe",
					Slug:     "recipe",
					Supports: []string{"title"},
				})
				require.NoError(t, err)
				counter.fieldErr = errors.New("boom")
			},
			run: func(port *assistantwire.AssistantPostTypePort) error {
				_, err := port.CountFieldValues(context.Background(), "recipe")
				return err
			},
			wantMsg: "could not count the posts for this post type; try again",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo, counter := newAdapterStubs()
			service := posttype.NewService(
				posttype.WithRepository(repo),
				posttype.WithContentCounter(counter),
			)
			tt.setup(t, service, counter)
			port := assistantwire.NewAssistantPostTypePort(service, counter)

			err := tt.run(port)

			if tt.wantMsg == "" {
				require.NoError(t, err)
				_, getErr := service.GetBySlug("recipe")
				require.NoError(t, getErr, "validation must not delete the type")
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantMsg)
			assert.ErrorIs(t, err, assistantdomain.ErrInvalidRequest)
		})
	}
}
